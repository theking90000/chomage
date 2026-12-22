package peering

import (
	"context"
	"errors"
	"strings"
	"time"

	machine "github.com/siderolabs/talos/pkg/machinery/api/machine"
	talos "github.com/siderolabs/talos/pkg/machinery/client"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
	"github.com/theking90000/chomage/infrastructure/internal/clients"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
)

const (
	configKind   = "MachineConfigs.config.talos.dev"
	bootKind     = "BootIDs.runtime.talos.dev"
	hardwareKind = "SystemInformations.hardware.talos.dev"
)

type client struct {
	prior       instance.Config
	list        func(context.Context, string, string, string) ([]byte, error)
	applyConfig func(context.Context, string, *machine.ApplyConfigurationRequest) (*machine.ApplyConfigurationResponse, error)
}

func open(ctx context.Context, prior instance.Config, a observe.Access) (client, func(), error) {
	raw, name, err := a.TalosClient()
	defer clear(raw)
	if err != nil || name != prior.Cluster.Name || prior.Tunnel == nil {
		return client{}, nil, observe.ErrProfile
	}
	hub := prior.NodeAddress(prior.Tunnel.Hub)
	if hub == "" {
		return client{}, nil, errRequest
	}
	api, err := clients.NewTalos(ctx, raw, name, hub)
	if err != nil {
		return client{}, nil, err
	}
	cl := client{prior: prior, list: api.Resources, applyConfig: func(ctx context.Context, node string, req *machine.ApplyConfigurationRequest) (*machine.ApplyConfigurationResponse, error) {
		return api.ApplyConfiguration(talos.WithNode(ctx, node), req)
	}}
	return cl, func() { api.Close() }, nil
}

// The enrolled hub endpoint is the sole proxy. Once installed, spokes
// are selected only by their authenticated /32.
func (cl client) target(name string) (string, error) {
	c := cl.prior
	if _, exists := c.Machines[name]; !exists || c.Tunnel == nil || c.Tunnel.Peers[name].Address == "" {
		return "", errRequest
	}
	hub := c.NodeAddress(c.Tunnel.Hub)
	if hub == "" {
		return "", errRequest
	}
	ip := c.NodeAddress(name)
	if name == c.Tunnel.Hub {
		ip = hub
	}
	return ip, nil
}

func read[T any](ctx context.Context, cl client, name, ns, kind string) (map[string]clients.Versioned[T], error) {
	ip, err := cl.target(name)
	if err != nil {
		return nil, err
	}
	out, err := cl.list(ctx, ip, ns, kind)
	defer clear(out)
	if err != nil {
		return nil, errors.Join(errObservation, ctx.Err())
	}
	values, ok := clients.VersionedResources[T](out, ip, ns, kind)
	if !ok {
		return nil, errObservation
	}
	return values, nil
}

func (cl client) boot(ctx context.Context, name string) (string, error) {
	record, err := read[struct{ BootID string }](ctx, cl, name, "runtime", bootKind)
	if err != nil {
		return "", err
	}
	id := record["boot-id"].Spec.BootID
	if len(record) != 1 || !coreapi.UUID(id) {
		return "", errObservation
	}
	return id, nil
}

// Inspect both views between boot checks. The caller must clear the
// private configuration immediately after comparison.
func (cl client) inspect(ctx context.Context, name string) (snapshot, []byte, error) {
	boot, err := cl.boot(ctx, name)
	if err != nil {
		return snapshot{}, nil, err
	}
	hosts, err := read[struct{ UUID string }](ctx, cl, name, "hardware", hardwareKind)
	if err != nil {
		return snapshot{}, nil, err
	}
	if len(hosts) != 1 || strings.ToLower(hosts["systeminformation"].Spec.UUID) != cl.prior.Machines[name].Identity.UUID {
		return snapshot{}, nil, errIdentity
	}
	configs, err := read[string](ctx, cl, name, "config", configKind)
	if err != nil {
		return snapshot{}, nil, err
	}
	active, saved := configs["v1alpha1"], configs["persistent"]
	now := snapshot{boot: boot}
	if active.Spec == "" {
		return snapshot{}, nil, errObservation
	}
	if len(configs) == 1 {
		if active.Version == "" {
			return snapshot{}, nil, errActiveOnly
		}
		now.activeOnlyVersion = active.Version
	} else if len(configs) != 2 || saved.Spec == "" {
		return snapshot{}, nil, errObservation
	}
	after, err := cl.boot(ctx, name)
	if err != nil {
		return snapshot{}, nil, err
	}
	if boot != after {
		return snapshot{}, nil, errIdentity
	}
	raw := []byte(active.Spec)
	now.active, err = talosconfig.ConfigDigest(raw)
	if active.Spec == saved.Spec {
		now.persistent = now.active
	} else if err == nil && saved.Spec != "" {
		persistent := []byte(saved.Spec)
		now.persistent, err = talosconfig.ConfigDigest(persistent)
		clear(persistent)
	}
	if err != nil {
		clear(raw)
		return snapshot{}, nil, errObservation
	}
	return now, raw, nil
}

type mode uint8

const (
	preview mode = iota
	trial
	persist
	previewNoReboot
)

// An RPC that returned an error may already have taken effect. Never
// replay the call. A new review checks the boot and current config records.
func (cl client) apply(ctx context.Context, name string, payload []byte, step mode) error {
	node, err := cl.target(name)
	if err != nil || len(payload) == 0 || len(payload) > resources.MaxDocument {
		return errRequest
	}
	req := &machine.ApplyConfigurationRequest{Data: payload}
	switch step {
	case trial, preview:
		req.Mode = machine.ApplyConfigurationRequest_TRY
		req.TryModeTimeout = durationpb.New(rollback)
		req.DryRun = step == preview
	case persist, previewNoReboot:
		req.DryRun = step == previewNoReboot
		req.Mode = machine.ApplyConfigurationRequest_NO_REBOOT
	default:
		return errRequest
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	resp, err := cl.applyConfig(ctx, node, req)
	if err != nil || ctx.Err() != nil || len(resp.GetMessages()) != 1 {
		return errors.Join(errUnconfirmed, ctx.Err())
	}
	result := resp.Messages[0]
	if result == nil || !clients.ValidNode(result.Metadata, node) || len(result.Warnings) > 0 || result.Mode != req.Mode {
		return errUnconfirmed
	}
	if step == preview {
		_, diff, found := strings.Cut(result.ModeDetails, "Config diff:\n")
		if !found || strings.TrimSpace(diff) == "" || strings.HasPrefix(strings.TrimSpace(diff), "No changes.") {
			return errPreview
		}
	}
	return nil
}
