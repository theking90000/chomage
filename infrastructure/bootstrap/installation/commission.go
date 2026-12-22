package installation

import (
	"context"
	"errors"
	"fmt"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/machines/commission"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
)

// A missing Kubernetes response is never permission to bootstrap etcd.
// The native commissioning check independently verifies the installed boot,
// empty data directory, service state and absence of an existing member.
func (i *installer) commission(ctx context.Context, state instance.Installation, fresh bool) (observe.Membership, error) {
	var none observe.Membership
	var boot string
	if fresh {
		state.Pending = instance.Prepared
		var err error
		boot, err = i.install(ctx, state)
		if err != nil {
			return none, err
		}
	}
	state.Pending = instance.Installing
	c := state.View(i.desired)
	i.opts.step("Checking the installed boot and etcd state")
	check := func(ctx context.Context) (proof, error) { return i.ops.check(ctx, c, i.pair) }
	var p proof
	var err error
	if i.opts.PlanOnly {
		p, err = check(ctx)
		if errors.Is(err, commission.ErrPending) {
			return none, Need{err.Error()}
		}
	} else {
		p, err = observeUntilReady(ctx, i.opts, check)
	}
	if errors.Is(err, commission.ErrEtcdActive) {
		return i.waitControlPlane(ctx, state)
	}
	if err != nil {
		return none, fmt.Errorf("etcd initialization withheld, %w", err)
	}
	if !coreapi.UUID(p.boot) || p.boot == boot || p.start == nil {
		return none, commission.ErrProof
	}
	if i.opts.PlanOnly {
		return none, Need{"Initialize the verified empty control plane"}
	}
	if err = i.verify(ctx); err != nil {
		return none, err
	}
	state.Pending = instance.StartingEtcd
	fmt.Fprintln(i.ui.Out, "Starting the control plane…")
	if err = p.start(ctx, state.View(i.desired), i.once()); err != nil && !errors.Is(err, commission.ErrAmbiguous) && !errors.Is(err, commission.ErrEtcdActive) {
		return none, err
	}
	return i.waitControlPlane(ctx, state)
}

func (i *installer) waitControlPlane(ctx context.Context, state instance.Installation) (observe.Membership, error) {
	var none observe.Membership
	if i.opts.PlanOnly {
		return none, Need{"Wait for existing etcd and Kubernetes to become ready"}
	}
	state.Pending = instance.StartingEtcd
	c := state.View(i.desired)
	i.opts.step("Waiting for etcd and Kubernetes readiness")
	uid, err := observeUntilReady(ctx, i.opts, func(ctx context.Context) (string, error) { return i.ops.ready(ctx, c, i.pair) })
	if err != nil {
		return none, fmt.Errorf("Kubernetes readiness unconfirmed, rerun chomage to inspect the cluster, %w", err)
	}
	if !coreapi.UUID(uid) {
		return none, commission.ErrIdentity
	}
	state.Pending, state.SystemUID = "", uid
	live, err := i.ops.membership(ctx, state.View(i.desired), i.pair)
	if err != nil {
		return none, err
	}
	if live.UID != uid {
		return none, commission.ErrIdentity
	}
	return live, nil
}
