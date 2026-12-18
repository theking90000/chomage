package peering

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
	"github.com/theking90000/chomage/infrastructure/machines/internal/clients"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
)

const (
	configKind   = "MachineConfigs.config.talos.dev"
	bootKind     = "BootIDs.runtime.talos.dev"
	hardwareKind = "SystemInformations.hardware.talos.dev"
)

type command func(context.Context, []byte, ...string) ([]byte, []byte, error)

type client struct {
	prior intent.Config
	run   command
}

func open(ctx context.Context, prior intent.Config, a observe.Access) (client, func(), error) {
	path, err := exec.LookPath("talosctl")
	if err != nil || !filepath.IsAbs(path) {
		return client{}, nil, errTool
	}
	b, selected, err := a.TalosClient()
	defer clear(b)
	if err != nil || selected != prior.Cluster.Name || len(b) == 0 {
		return client{}, nil, observe.ErrProfile
	}
	profile, err := clients.Seal(b)
	if err != nil {
		return client{}, nil, observe.ErrProfile
	}
	cmd := clients.Command{Path: path, Profile: profile, OutputLimit: 4 << 20, DiagnosticLimit: 1 << 20}
	run := func(ctx context.Context, input []byte, args ...string) ([]byte, []byte, error) {
		timeout := 15 * time.Second
		if len(input) > 0 {
			timeout = 30 * time.Second
		}
		child, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		return cmd.Run(child, input, args...)
	}
	out, diag, err := run(ctx, nil, "version", "--client", "--short")
	defer clear(out)
	defer clear(diag)
	if err != nil || len(diag) != 0 || string(out) != "Client:\nTalos "+talosconfig.Version+"\n" {
		profile.Close()
		return client{}, nil, errTool
	}
	return client{prior: prior, run: run}, func() { profile.Close() }, nil
}

// The enrolled hub endpoint is the sole proxy. Once installed, spokes
// are selected only by their authenticated /32.
func (cl client) target(name string) (string, []string, error) {
	c := cl.prior
	if c.Tunnel == nil || c.Tunnel.Peers[name].Address == "" || c.Machines[name].Address == "" {
		return "", nil, errRequest
	}
	hub := c.ClientAddress(c.Tunnel.Hub)
	if hub == "" {
		return "", nil, errRequest
	}
	ip := c.NodeAddress(name)
	if name == c.Tunnel.Hub {
		ip = hub
	}
	return ip, []string{"--talosconfig", "/proc/self/fd/3", "--context", c.Cluster.Name, "--endpoints", hub, "--nodes", ip}, nil
}

func read[T any](ctx context.Context, cl client, name, ns, kind string) (map[string]T, error) {
	ip, selector, err := cl.target(name)
	if err != nil {
		return nil, err
	}
	out, diag, err := cl.run(ctx, nil, append(selector, "get", kind, "--namespace", ns, "--output", "json")...)
	defer clear(out)
	defer clear(diag)
	if err != nil || len(diag) != 0 {
		return nil, errors.Join(errObservation, ctx.Err())
	}
	values, ok := clients.Resources[T](out, ip, ns, kind)
	if !ok {
		return nil, errObservation
	}
	return values, nil
}

// The Talos spec is the complete, sensitive multi-document YAML. Reduce
// it immediately to a digest. It must never enter a plan, log or file.
type configHash [32]byte

func (h *configHash) UnmarshalJSON(b []byte) error {
	var text string
	if len(b) > 2<<20 || json.Unmarshal(b, &text) != nil || len(text) == 0 {
		return errObservation
	}
	data := []byte(text)
	defer clear(data)
	sum, err := talosconfig.ConfigDigest(data)
	if err != nil {
		return errObservation
	}
	*h = sum
	return nil
}

func (cl client) boot(ctx context.Context, name string) (string, error) {
	record, err := read[struct{ BootID string }](ctx, cl, name, "runtime", bootKind)
	if err != nil {
		return "", err
	}
	id := record["boot-id"].BootID
	if len(record) != 1 || !intent.UUID(id) {
		return "", errObservation
	}
	return id, nil
}

func (cl client) inspect(ctx context.Context, name string) (snapshot, error) {
	boot, err := cl.boot(ctx, name)
	if err != nil {
		return snapshot{}, err
	}
	hosts, err := read[struct{ UUID string }](ctx, cl, name, "hardware", hardwareKind)
	if err != nil {
		return snapshot{}, err
	}
	if len(hosts) != 1 || strings.ToLower(hosts["systeminformation"].UUID) != cl.prior.Machines[name].Identity.UUID {
		return snapshot{}, errIdentity
	}
	configs, err := read[configHash](ctx, cl, name, "config", configKind)
	if err != nil {
		return snapshot{}, err
	}
	active, saved := configs["v1alpha1"], configs["persistent"]
	if len(configs) != 2 || active == (configHash{}) || saved == (configHash{}) {
		return snapshot{}, errObservation
	}
	after, err := cl.boot(ctx, name)
	if err != nil {
		return snapshot{}, err
	}
	if boot != after {
		return snapshot{}, errIdentity
	}
	return snapshot{boot: boot, active: active, persistent: saved}, nil
}

type mode uint8

const (
	preview mode = iota
	trial
	persist
)

// An RPC that returned an error may already have taken effect. Never
// replay the call. A new review checks both independent config records.
func (cl client) apply(ctx context.Context, name string, payload []byte, step mode) error {
	_, selector, err := cl.target(name)
	if err != nil || len(payload) == 0 || len(payload) > intent.MaxDocument {
		return errRequest
	}
	args := append(selector, "apply-config", "--file", "/dev/stdin")
	const applied = "Applied configuration without a reboot"
	const diff = "Dry run summary:\n" + applied + " (skipped in dry-run).\nConfig diff:\n\n"
	want := applied + "\n"
	switch step {
	case preview:
		args = append(args, "--mode", "try", "--timeout", rollback.String(), "--dry-run")
	case trial:
		args = append(args, "--mode", "try", "--timeout", rollback.String())
		want += "The config is applied in 'try' mode and will be automatically reverted back in " + rollback.String() + "\n"
	case persist:
		args = append(args, "--mode", "no-reboot")
	default:
		return errRequest
	}
	out, diag, e := cl.run(ctx, payload, args...)
	defer clear(out)
	defer clear(diag)
	ok := e == nil && ctx.Err() == nil && len(out) == 0
	if step == preview {
		if !ok || !bytes.HasPrefix(diag, []byte(diff)) {
			return errPreview
		}
		body := bytes.TrimSpace(diag[len(diff):])
		if len(body) == 0 || bytes.HasPrefix(body, []byte("No changes.")) {
			return errPreview
		}
		return nil
	}
	if !ok || !bytes.Equal(diag, []byte(want)) {
		return errors.Join(errUnconfirmed, ctx.Err())
	}
	return nil
}
