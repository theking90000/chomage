package installation

import (
	"context"
	"errors"
	"fmt"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/machines/commission"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
)

// A missing Kubernetes response is never permission to bootstrap etcd.
// The native commissioning check independently verifies the installed boot,
// empty data directory, service state and absence of an existing member.
func (i *installer) commission(ctx context.Context, c intent.Config, fresh bool) (observe.Membership, error) {
	var none observe.Membership
	var boot string
	if fresh {
		c.Cluster.Trust.Pending = intent.Prepared
		var err error
		boot, err = i.install(ctx, c)
		if err != nil {
			return none, err
		}
	}
	c.Cluster.Trust.Pending = intent.Installing
	i.opts.step("Verifying the installed boot and empty etcd directory")
	check := func(ctx context.Context) (proof, error) { return i.ops.check(ctx, c, i.dir) }
	var p proof
	var err error
	if fresh {
		p, err = observeUntilReady(ctx, check)
	} else {
		p, err = check(ctx)
	}
	if err != nil {
		return none, fmt.Errorf("cannot prove this control plane has empty etcd, no initialization attempted. Check Talos and Kubernetes readiness and rerun chomage, %w", err)
	}
	if !intent.UUID(p.boot) || p.boot == boot || p.start == nil {
		return none, commission.ErrProof
	}
	if i.opts.PlanOnly {
		return none, Need{"Initialize the verified empty control plane"}
	}
	if err = i.verify(ctx); err != nil {
		return none, err
	}
	c.Cluster.Trust.Pending = intent.StartingEtcd
	fmt.Fprintln(i.ui.out, "Starting the control plane…")
	if err = p.start(ctx, c, i.once()); err != nil && !errors.Is(err, commission.ErrAmbiguous) {
		return none, err
	}
	i.opts.step("Waiting for etcd and Kubernetes readiness")
	uid, err := observeUntilReady(ctx, func(ctx context.Context) (string, error) { return i.ops.ready(ctx, c, i.dir) })
	if err != nil {
		return none, fmt.Errorf("Kubernetes readiness unconfirmed, rerun chomage to inspect the cluster, %w", err)
	}
	if !intent.UUID(uid) {
		return none, commission.ErrIdentity
	}
	c.Cluster.Trust.Pending = ""
	c.Cluster.Trust.SystemUID = uid
	live, err := i.ops.membership(ctx, c, i.dir)
	if err != nil {
		return none, err
	}
	if live.UID != uid {
		return none, commission.ErrIdentity
	}
	return live, nil
}
