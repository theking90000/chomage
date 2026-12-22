package installation

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/infrastructure/machines/peering"
)

// memberOrder uses the same verified membership for planning and joining.
// Resume an existing transition first, then grow the voting set one node at a time.
func memberOrder(desired instance.Config, registered map[string]coreapi.Machine, prepared string) []string {
	var resume, planes, relays, others []string
	for _, name := range desired.Names() {
		if _, ok := registered[name]; ok || desired.Machines[name].Role == "" {
			continue
		}
		switch {
		case name == prepared:
			resume = append(resume, name)
		case desired.Machines[name].Role == "controlplane":
			planes = append(planes, name)
		case desired.Tunnel != nil && desired.Tunnel.Members[desired.NodeAddress(name)].Relay:
			relays = append(relays, name)
		default:
			others = append(others, name)
		}
	}
	return slices.Concat(resume, planes, relays, others)
}

func (i *installer) join(ctx context.Context, state instance.Installation) error {
	name := state.Joining
	m, err := i.ops.machine(ctx, i.desired, i.pair, name)
	fresh := errors.Is(err, observe.ErrTalosUnavailable)
	if i.opts.PlanOnly {
		if fresh {
			if err := i.requireProvisioning(name); err != nil {
				return err
			}
			return Need{"Verify Debian and request disk approval before preparing peers and joining " + i.desired.Machines[name].Role + " " + name}
		}
		if err != nil {
			return err
		}
		return Need{"Verify the existing Talos boot and wait for " + name + " to register"}
	}
	if fresh {
		m, err = i.discoverDebian(ctx, name)
	}
	if err != nil {
		return err
	}
	var boot string
	if fresh {
		if name == i.opts.Replace {
			want := i.replacementTarget
			if want.Provisioning == nil || m.Provisioning == nil || *want.Provisioning != *m.Provisioning ||
				want.Identity != m.Identity || want.Arch != m.Arch || want.Firmware != m.Firmware {
				return errors.New("replacement hardware or SSH identity changed after review, verify the host and disk")
			}
		}
		target := state
		target.Machines = maps.Clone(state.Machines)
		target.Machines[name] = m
		target.Pending = instance.Prepared
		boot, err = i.install(ctx, target)
		if err != nil {
			return err
		}
	}
	return i.finishJoin(ctx, state, m, boot)
}

func (i *installer) finishJoin(ctx context.Context, state instance.Installation, m coreapi.Machine, boot string) error {
	name := state.Joining
	registered := state.Machines
	state.Machines = maps.Clone(registered)
	state.Machines[name] = m
	state.Pending = instance.Installing
	c := state.View(i.desired)
	installed, err := observeUntilReady(ctx, i.opts, func(ctx context.Context) (string, error) { return i.ops.joined(ctx, c, i.pair) })
	if err != nil {
		return err
	}
	if installed == boot || !coreapi.UUID(installed) {
		return errors.New("unverified member boot")
	}
	if err := i.verify(ctx); err != nil {
		return err
	}
	registered[name] = m
	return nil
}

func (i *installer) preparePeers(ctx context.Context, c instance.Config) error {
	return i.ops.peers(ctx, c, i.pair, peering.Review{
		Verify:  i.verify,
		Confirm: func(ctx context.Context, _, _ string) error { return i.verify(ctx) },
		Plan: func(ctx context.Context, host string, raw []byte) (talosconfig.PeerChange, error) {
			return i.keys.PeerChange(ctx, c, host, raw)
		},
	})
}

// Before interrupting Debian or sending an installer, those members must
// already have the exact public peer sets that will admit this member.
func checkExisting(ctx context.Context, c instance.Config, pair *observe.Profiles) error {
	existing, _, err := c.JoinNetworks()
	if err != nil {
		return err
	}
	extended := make(map[string]bool, len(existing.Machines))
	for name := range existing.Machines {
		extended[name] = true
	}
	a, err := observe.WithProfiles(existing, pair)
	if err != nil {
		return err
	}
	return a.CheckMembers(ctx, c, extended)
}

func joined(ctx context.Context, c instance.Config, pair *observe.Profiles) (string, error) {
	prior, _, err := c.JoinNetworks()
	if err != nil {
		return "", err
	}
	a, err := observe.WithProfiles(prior, pair)
	if err != nil {
		return "", err
	}
	return a.Joined(ctx, c)
}
