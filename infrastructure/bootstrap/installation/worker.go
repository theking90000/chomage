package installation

import (
	"context"
	"errors"
	"maps"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/infrastructure/machines/peering"
)

// Retain the existing one-at-a-time worker checks for declared guests.
func (i *installer) join(ctx context.Context, state intent.Installation) error {
	name := state.Joining
	m, err := i.ops.machine(ctx, i.desired, i.dir, name)
	fresh := errors.Is(err, observe.ErrTalosUnavailable)
	if i.opts.PlanOnly {
		if fresh {
			return Need{"Verify Debian and request disk approval before preparing peers and joining worker " + name}
		}
		if err != nil {
			return err
		}
		return Need{"Verify the existing Talos boot and wait for worker " + name + " to register"}
	}
	if fresh {
		m, err = i.discoverDebian(ctx, name)
	}
	if err != nil {
		return err
	}
	registered := state.Machines
	state.Machines = maps.Clone(registered)
	state.Machines[name] = m
	var boot string
	if fresh {
		state.Pending = intent.Prepared
		boot, err = i.install(ctx, state)
		if err != nil {
			return err
		}
	}
	state.Pending = intent.Installing
	c := state.View(i.desired)
	installed, err := observeUntilReady(ctx, i.opts, func(ctx context.Context) (string, error) { return i.ops.joined(ctx, c, i.dir) })
	if err != nil {
		return err
	}
	if installed == boot || !intent.UUID(installed) {
		return errors.New("unverified worker boot")
	}
	if err := i.verify(ctx); err != nil {
		return err
	}
	registered[name] = m
	return nil
}

func (i *installer) preparePeers(ctx context.Context, c intent.Config) error {
	return i.ops.peers(ctx, c, i.dir, peering.Review{
		Verify:  i.verify,
		Confirm: func(ctx context.Context, _, _ string) error { return i.verify(ctx) },
		Plan: func(ctx context.Context, host string, raw []byte) (talosconfig.PeerChange, error) {
			return i.keys.PeerChange(ctx, c, host, raw)
		},
	})
}

// Before interrupting Debian or sending an installer, those members must
// already have the exact public peer sets that will admit this worker.
func checkExisting(ctx context.Context, c intent.Config, dir string) error {
	existing, _, err := c.JoinNetworks()
	if err != nil {
		return err
	}
	extended := make(map[string]bool, len(existing.Machines))
	for name := range existing.Machines {
		extended[name] = true
	}
	a, err := observe.InDirectory(existing, dir)
	if err != nil {
		return err
	}
	return a.CheckMembers(ctx, c, extended)
}

func joined(ctx context.Context, c intent.Config, dir string) (string, error) {
	prior, _, err := c.JoinNetworks()
	if err != nil {
		return "", err
	}
	a, err := observe.InDirectory(prior, dir)
	if err != nil {
		return "", err
	}
	return a.Joined(ctx, c)
}
