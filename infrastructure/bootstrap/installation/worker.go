package installation

import (
	"context"
	"errors"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/infrastructure/machines/peering"
)

// Retain the existing one-at-a-time worker checks for declared guests.
func (i *installer) join(ctx context.Context, seen map[string]intent.Machine, uid, name string) error {
	m, err := i.ops.machine(ctx, i.desired, i.dir, name)
	fresh := errors.Is(err, observe.ErrTalosUnavailable)
	if fresh {
		m, err = i.discoverDebian(ctx, name)
	}
	if err != nil {
		return err
	}
	seen[name] = m
	c := i.view(seen, uid)
	c.Cluster.Trust.Joining = name
	var boot string
	if fresh {
		c.Cluster.Trust.Pending = intent.Prepared
		boot, err = i.install(ctx, c)
		if err != nil {
			return err
		}
	}
	c.Cluster.Trust.Pending = intent.Installing
	installed, err := observeUntilReady(ctx, i.opts, func(ctx context.Context) (string, error) { return i.ops.joined(ctx, c, i.dir) })
	if err != nil {
		return err
	}
	if installed == boot || !intent.UUID(installed) {
		return errors.New("unverified worker boot")
	}
	return i.verify(ctx)
}

func (i *installer) preparePeers(ctx context.Context, c intent.Config) error {
	return i.ops.peers(ctx, c, i.dir, peering.Review{
		Verify:  i.verify,
		Confirm: func(ctx context.Context, _, _ string) error { return i.verify(ctx) },
		Plan: func(ctx context.Context, host string) (talosconfig.PeerChange, error) {
			return i.keys.PeerChange(ctx, c, host)
		},
	})
}

// Before allocating a new identity, compare against enrolled members only.
// Before interrupting Debian or sending an installer, those members must
// already have the exact public peer sets that will admit this worker.
func checkExisting(ctx context.Context, c intent.Config, dir string) error {
	if c.ValidateCredentials() != nil || c.Tunnel == nil || !intent.UUID(c.Cluster.Trust.SystemUID) {
		return errors.New("cannot establish the existing cluster identity")
	}
	existing := c.Enrolled()
	expected := existing
	var extended map[string]bool
	if c.Cluster.Trust.Joining != "" {
		var err error
		existing, _, err = c.JoinNetworks()
		if err != nil {
			return err
		}
		expected = c
		extended = make(map[string]bool, len(existing.Machines))
		for name := range existing.Machines {
			extended[name] = true
		}
	}
	a, err := observe.InDirectory(existing, dir)
	if err != nil {
		return err
	}
	return a.CheckMembers(ctx, expected, extended)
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
