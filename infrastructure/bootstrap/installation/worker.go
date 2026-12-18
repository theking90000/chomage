package installation

import (
	"context"
	"errors"
	"fmt"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/infrastructure/machines/peering"
)

func workerPlan(c intent.Config) (string, error) {
	name := c.InstallTarget()
	if c.Tunnel == nil || !intent.Name(name) || c.Machines[name].Role != "worker" {
		return "", errors.New("a new worker needs a declared Tunnel and a bound hub")
	}
	if _, err := talosconfig.TunnelMesh(c); err != nil {
		return "", err
	}
	switch c.Cluster.Trust.Pending {
	case "":
		return "Verify the existing cluster, discover Debian worker " + name + " and confirm its public WireGuard egress address", nil
	case intent.Prepared:
		return "Check existing members and review peer changes before authorizing a one-time RAM boot for " + name, nil
	case intent.Booting:
		return "Verify the current maintenance console fingerprint before approving installation on worker " + name, nil
	case intent.Installing:
		return "Observe worker " + name + " through the hub and verify its registered Kubernetes identity without repeating installation", nil
	default:
		return "", errCheckpoint
	}
}

func (i *installer) verifyCheckpoint(ctx context.Context) error {
	if err := i.keys.Verify(i.git.checkout.Directory(), i.current); err != nil {
		return err
	}
	return i.git.verify(ctx, i.current)
}

// Enroll one worker using the same discovery and public constraints as
// the hub. Only the operator can confirm what the hub sees after NAT.
func (i *installer) enrollWorker(ctx context.Context, name string, m intent.Machine, summary string) error {
	c := i.current
	if c.Tunnel == nil || name != c.InstallTarget() || !c.Machines[name].MatchesDiscovery(name, m) || m.Role != "worker" {
		return errCheckpoint
	}
	question := "Public IPv4 from which " + name + " will send WireGuard packets after NAT"
	suggested := ""
	if intent.TransportSource(m.Address) {
		suggested = m.Address
		question += " [" + suggested + "]"
	}
	source, err := i.ui.ask(ctx, question)
	if err != nil {
		return err
	}
	if source == "" {
		source = suggested
	}
	if source == "" {
		return errCancelled
	}
	if !intent.TransportSource(source) {
		return errors.New("expected a single public egress IPv4 address for this worker")
	}
	summary += fmt.Sprintf("\nConfirm the hub sees UDP from %s/32. The worker must be able to reach %s and keep this source.\nPublish the verified hardware, address assignment and encrypted peer key. The cluster authority is unchanged. This step leaves Debian running.", source, c.Tunnel.Endpoint)
	if err = i.ui.confirm(ctx, describeGuest(c, name, m)+summary, "enroll "+name); err != nil {
		return err
	}
	if err = i.verifyExisting(ctx); err != nil {
		return err
	}
	after, ring, err := i.keys.PrepareWorker(ctx, c, m, source)
	if err != nil {
		return err
	}
	return i.save(ctx, after, ring)
}

func (i *installer) preparePeers(ctx context.Context) error {
	c := i.current
	dir, err := i.keys.Runtime()
	if err != nil {
		return err
	}
	return i.ops.peers(ctx, c, dir, peering.Review{
		Verify: i.verifyCheckpoint, Confirm: i.ui.confirm,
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
		return errCheckpoint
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

func (i *installer) verifyExisting(ctx context.Context) error {
	if i.current.Cluster.Trust.SystemUID == "" {
		return nil
	}
	if err := i.verifyCheckpoint(ctx); err != nil {
		return err
	}
	dir, err := i.keys.Runtime()
	if err != nil {
		return err
	}
	if err = i.ops.members(ctx, i.current, dir); err != nil {
		return fmt.Errorf("existing members could not be verified, %w", err)
	}
	return i.verifyCheckpoint(ctx)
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

// Only read access to an authenticated worker is permitted on resume from
// installing. Even an ambiguous response cannot trigger an etcd bootstrap.
func (i *installer) finishWorker(ctx context.Context) error {
	c := i.current
	t := c.Cluster.Trust
	if t.Joining == "" || t.Pending != intent.Installing || c.ValidateCredentials() != nil {
		return errCheckpoint
	}
	dir, err := i.keys.Runtime()
	if err != nil {
		return err
	}
	fmt.Fprintln(i.ui.out, "Waiting for the installed worker to register on its private address and the existing cluster to report healthy membership.")
	boot, err := observeUntilReady(ctx, func(ctx context.Context) (string, error) { return i.ops.joined(ctx, c, dir) })
	if err != nil {
		return fmt.Errorf("worker not confirmed, inspect the console and resume without repeating the disk request, %w", err)
	}
	if !intent.UUID(boot) || boot == i.debianBoot || boot == i.maintenanceBoot {
		return errCheckpoint
	}
	description := describe(c) + "\nVerified worker boot " + boot + " on cluster " + t.SystemUID + ". Publish its completed enrollment on main."
	if err = i.ui.confirm(ctx, description, "bind "+t.Joining); err != nil {
		return err
	}
	if err = i.verifyCheckpoint(ctx); err != nil {
		return err
	}
	recheck, err := i.ops.joined(ctx, c, dir)
	if err != nil {
		return err
	}
	if recheck != boot {
		return errCheckpoint
	}
	return i.advance(ctx, "", t.SystemUID)
}
