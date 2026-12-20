package peering

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
)

// NetworkEdit computes only the owned network delta. The callback borrows
// the authenticated active configuration and returns a private payload.
type NetworkEdit func(string, []byte, observe.HostNetwork) ([]byte, error)

// Networks preflights every affected member before changing any of them.
// A nil authorize function means inspection only, including no server dry run.
func Networks(ctx context.Context, c intent.Config, a observe.Access, hosts map[string]observe.HostNetwork, edit NetworkEdit, authorize func(context.Context, string) error) ([]string, error) {
	if err := a.Recheck(c); err != nil {
		return nil, err
	}
	cl, closeClient, err := open(ctx, c, a)
	if err != nil {
		return nil, err
	}
	defer closeClient()
	return cl.networks(ctx, hosts, edit, authorize)
}

func (cl client) networks(ctx context.Context, hosts map[string]observe.HostNetwork, edit NetworkEdit, authorize func(context.Context, string) error) ([]string, error) {
	c := cl.prior
	// Keep the private management proxy available while changing workers.
	order := slices.DeleteFunc(c.Names(), func(n string) bool { return n == c.Tunnel.Hub })
	order = append(order, c.Tunnel.Hub)
	var changes []string
	start := map[string]snapshot{}
	desired := map[string][32]byte{}
	plan := func(name string) (snapshot, []byte, error) {
		host, ok := hosts[name]
		evidence := host.Evidence
		if !ok || evidence == nil {
			return snapshot{}, nil, errObservation
		}
		// Before a join verify persistence on every existing member.
		// Check grants on control planes and the complete private API
		// address list on every node in a multi-control-plane cluster.
		if host.Boot == "" && c.Machines[name].Role != "controlplane" && len(c.ControlPlanes()) == 1 && !evidence.Additional && evidence.Previous == nil {
			return snapshot{}, nil, nil
		}
		now, raw, err := cl.readConfig(ctx, name, host.Boot != "")
		defer clear(raw)
		if err != nil {
			return snapshot{}, nil, err
		}
		if host.Boot != "" && now.boot != host.Boot {
			return snapshot{}, nil, errIdentity
		}
		if now.active != now.persistent {
			return snapshot{}, nil, errConflict
		}
		out, err := edit(name, raw, host)
		if err == nil && out == nil && (evidence.Previous != nil || evidence.AdditionalDrift) {
			return snapshot{}, nil, errors.New("live WireGuard state differs from the stored Talos configuration")
		}
		return now, out, err
	}
	for _, name := range order {
		now, out, err := plan(name)
		if err != nil {
			clear(out)
			return nil, fmt.Errorf("%s, %w", name, err)
		}
		if out == nil {
			continue
		}
		sum, err := talosconfig.ConfigDigest(out)
		clear(out)
		if err != nil || sum == now.active {
			return nil, errConflict
		}
		start[name], desired[name] = now, sum
		changes = append(changes, name)
	}
	if authorize != nil {
		for _, name := range changes {
			now, out, err := plan(name)
			if err == nil && now != start[name] {
				err = errConflict
			}
			if err == nil {
				err = cl.noReboot(ctx, name, now, desired[name], out, hosts[name].Boot != "", authorize)
			}
			clear(out)
			if err != nil {
				return nil, fmt.Errorf("%s, %w", name, err)
			}
		}
	}
	return changes, ctx.Err()
}

// One preview and at most one dispatch, conditional on the same source,
// hardware, boot and both config digests. Read back even after a lost reply.
func (cl client) noReboot(ctx context.Context, name string, start snapshot, desired [32]byte, payload []byte, requirePersistent bool, authorize func(context.Context, string) error) error {
	digest, err := talosconfig.ConfigDigest(payload)
	if err != nil || digest != desired || start.active != start.persistent || start.active == desired {
		return errConflict
	}
	if err = cl.apply(ctx, name, payload, previewNoReboot); err != nil {
		return err
	}
	if err = authorize(ctx, name); err != nil {
		return err
	}
	check := func(want snapshot) error {
		now, raw, err := cl.readConfig(ctx, name, requirePersistent)
		clear(raw)
		if err != nil {
			return err
		}
		return now.check(want)
	}
	if err = check(start); err != nil {
		return err
	}
	dispatched := cl.apply(ctx, name, payload, persist)
	if err = check(snapshot{start.boot, desired, desired}); err != nil {
		return errors.Join(errUnconfirmed, dispatched, err)
	}
	return dispatched
}

// ControlPlaneRequests uses the same guarded no-reboot protocol for the
// narrow Talos resource adjustment.
func ControlPlaneRequests(ctx context.Context, c intent.Config, a observe.Access, name string, verify func(context.Context) error) error {
	if err := a.Recheck(c); err != nil {
		return err
	}
	cl, closeClient, err := open(ctx, c, a)
	if err != nil {
		return err
	}
	defer closeClient()
	return cl.controlPlaneRequests(ctx, name, verify)
}

func (cl client) controlPlaneRequests(ctx context.Context, name string, verify func(context.Context) error) error {
	m := cl.prior.Machines[name]
	if m.Role != "controlplane" || verify == nil {
		return errRequest
	}
	now, raw, err := cl.readConfig(ctx, name, false)
	defer clear(raw)
	if err != nil {
		return err
	}
	if now.active != now.persistent {
		return errConflict
	}
	out, err := talosconfig.WithControlPlaneRequests(raw, m.Hostname)
	defer clear(out)
	if err != nil {
		return err
	}
	sum, err := talosconfig.ConfigDigest(out)
	if err != nil || now.active == sum {
		return err
	}
	return cl.noReboot(ctx, name, now, sum, out, false, func(ctx context.Context, _ string) error { return verify(ctx) })
}

// SwitchRelay uses the same conditional protocol as a normal network edit.
// The caller has verified the target hardware and current WireGuard layout.
func SwitchRelay(ctx context.Context, c intent.Config, a observe.Access, name string, t *intent.Tunnel, from, to string, verify func(context.Context) error) error {
	cl, closeClient, err := open(ctx, c, a)
	if err != nil {
		return err
	}
	defer closeClient()
	start, raw, err := cl.readConfig(ctx, name, false)
	defer clear(raw)
	if err != nil {
		return err
	}
	out, err := talosconfig.WithRelay(raw, c, name, t, from, to)
	defer clear(out)
	if err != nil || out == nil {
		return err
	}
	sum, err := talosconfig.ConfigDigest(out)
	if err != nil {
		return err
	}
	return cl.noReboot(ctx, name, start, sum, out, false, func(ctx context.Context, _ string) error { return verify(ctx) })
}
