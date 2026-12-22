package main

import (
	"context"

	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/integrations/flux/controllers"
)

func compare(c instance.Config, d observe.Discovery) reconcile.Plan {
	p := reconcile.Compare(c, d.State)
	p.Blockers = append(p.Blockers, d.Issues...)
	return p
}

func controllerCandidate(c instance.Config, d observe.Discovery, p reconcile.Plan) bool {
	return c.GitOps != nil && len(d.Issues) == 0 && p.AllowsFlux(c, d.State)
}

func (live liveSession) reconcileControllers(ctx context.Context, cmd command, c instance.Config, access observe.Access, d observe.Discovery, p reconcile.Plan) (observe.Discovery, reconcile.Plan, *controllers.Result) {
	cmd.step("Checking Flux controller installation")
	authorize := func(config instance.Config, _ []string) bool {
		return !cmd.planOnly && config.Cluster.Trust == c.Cluster.Trust && live.source.Verify(ctx) == nil
	}
	result, err := controllers.Run(ctx, c, controllers.Options{
		Access: access, Helm: len(c.Applications) != 0, PlanOnly: cmd.planOnly, Authorize: authorize, Step: cmd.step, Detail: cmd.detail,
	})
	switch {
	case err != nil:
		p.Block("flux", "installation", err.Error())
	case result.Verified && len(result.Applied) == 0 && p.Converged():
		return d, p, nil
	case !result.Verified:
		p = reconcile.Plan{Changes: []reconcile.Finding{}, Blockers: []reconcile.Finding{}}
		for _, op := range result.Proposed {
			p.Change("flux", "install", op)
		}
		if result.Pending != "" {
			p.Change("flux", "pending", result.Pending)
		}
		if p.Converged() {
			p.Block("flux", "unknown", "controller readiness unconfirmed")
		}
	default:
		// Delivery uses fresh health and capacity evidence after any install.
		cmd.step("Rechecking platform health after Flux installation")
		if updated, e := access.Live(ctx, c); e != nil {
			p.Block("flux", "observation", e.Error())
		} else {
			d = updated
			p = compare(c, d)
		}
	}
	return d, p, &result
}
