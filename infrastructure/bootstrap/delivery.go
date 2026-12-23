package main

import (
	"context"
	"maps"
	"slices"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/internal/review"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/integrations/flux/delivery"
)

// Project only delivery credentials. Keep a failed or pending delivery in
// the plan and record network verification only after a verified delivery.
func (live liveSession) deliver(ctx context.Context, cmd command, c instance.Config, access observe.Access, state reconcile.State, p *reconcile.Plan) (*delivery.Result, error) {
	cmd.detail("Preparing GitOps credentials")
	operatorIdentity := live.profile.OperatorIdentity()
	defer clear(operatorIdentity)
	reader, hosts, writer, e := live.profile.DeliveryKeys(c)
	if e != nil {
		return nil, e
	}
	defer clear(reader)
	defer clear(writer)
	registryAuth, e := live.profile.RegistryAuth(c)
	if e != nil {
		return nil, e
	}
	result, e := delivery.Reconcile(ctx, c, live.source, state, delivery.Options{
		Bundle: live.bundle,
		ProjectOpaque: func(name string, request coreapi.KeyDelivery, use func([]byte) error) error {
			return live.profile.ProjectOpaque(live.source.Directory(), name, request, use)
		},
		Approve: func(ctx context.Context, question string) error {
			return (review.Terminal{}).Interactive(func(t review.Terminal) error {
				return review.Ask(ctx, t.Out, t.Line, question)
			})
		},
		PlanOnly: cmd.planOnly, Runtime: live.gitDir, Step: cmd.step, Detail: cmd.detail, Access: access,
		Reader: reader, KnownHosts: hosts, ClusterWriter: writer, RegistryAuth: registryAuth, OperatorIdentity: operatorIdentity,
	})

	if e != nil {
		p.Block("gitops", delivery.BlockerCode(e), e.Error())
		if !cmd.planOnly {
			return &result, nil
		}
	}
	if !result.Verified {
		for _, op := range result.Proposed {
			p.Change("gitops", "drift", op)
		}
		if result.Pending != "" {
			p.Change("gitops", "pending", result.Pending)
		}
	} else {
		for _, name := range append([]string{c.Tunnel.Name}, slices.Sorted(maps.Keys(c.Additional))...) {
			if err := recordNetworkVerification(ctx, access, live.source.Desired, live.keys, name, cmd.planOnly, p); err != nil {
				p.Block(name, "verification", err.Error())
			}
		}
	}
	return &result, nil
}
