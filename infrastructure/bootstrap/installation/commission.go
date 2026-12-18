package installation

import (
	"context"
	"errors"
	"fmt"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/artifacts"
	"github.com/theking90000/chomage/infrastructure/machines/commission"
	"github.com/theking90000/chomage/infrastructure/machines/maintenance"
)

// The only entry point to disk installation is a verified maintenance boot.
// The independent fingerprint comes from the current provider console.
func (i *installer) install(ctx context.Context) error {
	c := i.current
	name := c.InstallTarget()
	m := c.Machines[name]
	prompt := "\n" + describe(c) + "\nWait for Talos maintenance mode. Use the independent console for this guest.\nEnter the current base64 certificate fingerprint from the displayed --cert-fingerprint option, or press Enter to stop."
	check := "check debian " + name
	if i.debianBoot == "" {
		prompt += fmt.Sprintf("\nIf the console shows the enrolled Debian system and you have ruled out a pending handoff, type %q for a read-only check.", check)
	}
	pin, err := i.ui.ask(ctx, prompt)
	if err != nil {
		return err
	}
	if pin == "" {
		return errCancelled
	}
	if pin == check {
		if i.debianBoot != "" {
			return errCancelled
		}
		boot, err := i.ui.ask(ctx, "In the provider console, run cat /proc/sys/kernel/random/boot_id on Debian. Enter its UUID, or press Enter to stop.")
		if err != nil {
			return err
		}
		if !intent.UUID(boot) {
			return errCancelled
		}
		return i.ramBoot(ctx, boot)
	}
	f, err := i.ops.maintenance(ctx, c, pin)
	if err != nil {
		return err
	}
	if !intent.UUID(f.BootID) || i.debianBoot == f.BootID {
		return maintenance.ErrIdentity
	}
	if err = verifyUplink(c, f.Address, f.PrefixLength, f.Gateway, nil); err != nil {
		return err
	}
	release, err := artifacts.Select(c.Cluster.Talos, m.Arch)
	if err != nil {
		return err
	}
	material, err := i.keys.MachineConfig(ctx, c)
	if err != nil {
		return err
	}
	defer clear(material)
	description := fmt.Sprintf("%s\nVerified maintenance boot %s · %d partition(s) · gateway %s\nInstaller %s\nThis will replace Debian and can destroy ALL data on %s. Verify backups, console recovery and exclusive access. Recovery of the old disk requires a separate backup or provider reinstall.\nPublish the installing checkpoint and send one installation request to this guest.", describe(c), f.BootID, f.Partitions, f.Gateway, release.Installer, m.Identity.Disk)
	if err = i.ui.confirm(ctx, description, "erase "+name+" "+m.Identity.Disk); err != nil {
		return err
	}
	if err := i.verifyExisting(ctx); err != nil {
		return err
	}
	// Check the specific boot and storage again after the operator review.
	now, err := i.ops.maintenance(ctx, c, pin)
	if err != nil {
		return err
	}
	if now != f {
		return maintenance.ErrIdentity
	}
	previous := i.git.checkout.Revision()
	if err = i.advance(ctx, intent.Installing, ""); err != nil {
		return err
	}
	if err := i.verifyCheckpoint(ctx); err != nil {
		return err
	}
	i.maintenanceBoot = f.BootID
	err = i.withReservation(previous, intent.Installing, func(verify func(context.Context) error) error {
		return i.ops.install(ctx, i.current, pin, material, maintenance.Approval{Facts: f, Verify: verify})
	})
	if errors.Is(err, maintenance.ErrApplyUnconfirmed) {
		fmt.Fprintln(i.ui.out, "Installation acknowledgement unavailable. Checking only the authenticated installed system.")
		return ctx.Err()
	}
	return err
}

func (i *installer) startEtcd(ctx context.Context) error {
	c := i.current
	if c.Cluster.Trust.SystemUID != "" || c.Cluster.Trust.Joining != "" {
		return errCheckpoint
	}
	dir, err := i.keys.Runtime()
	if err != nil {
		return err
	}
	fmt.Fprintln(i.ui.out, "Waiting for a new authenticated Talos boot and positive evidence of an empty etcd directory.")
	p, err := observeUntilReady(ctx, func(ctx context.Context) (proof, error) { return i.ops.check(ctx, c, dir) })
	if err != nil {
		return fmt.Errorf("installed system unconfirmed, check the console and resume without repeating the disk request, %w", err)
	}
	if !intent.UUID(p.boot) || p.boot == i.maintenanceBoot || p.start == nil {
		return commission.ErrProof
	}
	description := describe(c) + "\nVerified installed boot " + p.boot + ". This machine will be the sole etcd voter.\nConfirm that no earlier cluster or snapshot must be recovered. Publish the next checkpoint and initialize etcd once."
	if err = i.ui.confirm(ctx, description, "initialize "+c.Cluster.Name); err != nil {
		return err
	}
	previous := i.git.checkout.Revision()
	if err = i.advance(ctx, intent.StartingEtcd, ""); err != nil {
		return err
	}
	err = i.withReservation(previous, intent.StartingEtcd, func(verify func(context.Context) error) error {
		return p.start(ctx, i.current, verify)
	})
	if errors.Is(err, commission.ErrAmbiguous) {
		fmt.Fprintln(i.ui.out, "The etcd request may have been accepted. Checking readiness without repeating it.")
		return ctx.Err()
	}
	return err
}

func (i *installer) bind(ctx context.Context) error {
	c := i.current
	if c.Cluster.Trust.SystemUID != "" || c.Cluster.Trust.Joining != "" {
		return errCheckpoint
	}
	dir, err := i.keys.Runtime()
	if err != nil {
		return err
	}
	fmt.Fprintln(i.ui.out, "Waiting for Talos health, one healthy voter, Kubernetes readiness and an authenticated system identity.")
	uid, err := observeUntilReady(ctx, func(ctx context.Context) (string, error) { return i.ops.ready(ctx, c, dir) })
	if err != nil {
		return fmt.Errorf("readiness unconfirmed, resume by running bootstrap again, never repeat etcd initialization, %w", err)
	}
	if !intent.UUID(uid) {
		return commission.ErrIdentity
	}
	// A restart at starting-etcd authorizes observations only. Even after a
	// proven successful boot, publication needs fresh operator authorization.
	if err = i.ui.confirm(ctx, describe(c)+"\nKubernetes is ready. Bind the verified kube-system UID "+uid+" and publish the completed Key resources to main.", "bind "+c.Cluster.Name); err != nil {
		return err
	}
	verified, err := i.ops.ready(ctx, c, dir)
	if err != nil {
		return err
	}
	if uid != verified {
		return commission.ErrIdentity
	}
	return i.advance(ctx, "", uid)
}
