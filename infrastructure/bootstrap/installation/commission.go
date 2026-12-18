package installation

import (
	"context"
	"errors"
	"fmt"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/machines/commission"
)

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
		return fmt.Errorf("installed system unconfirmed, rerun bootstrap to check progress without repeating the disk request, %w", err)
	}
	if !intent.UUID(p.boot) || p.boot == i.debianBoot || p.start == nil {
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
