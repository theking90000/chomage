package main

import (
	"context"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/integrations/flux/controllers"
)

func compare(c intent.Config, d observe.Discovery) reconcile.Plan {
	p := reconcile.Compare(c, d.State)
	p.Blockers = append(p.Blockers, d.Issues...)
	return p
}

// Controller installation is only a possible next step when the entire
// underlying platform is healthy. An incomplete read never implies absence.
// The controller installer independently inventories each prospective object.
func controllerCandidate(c intent.Config, d observe.Discovery, p reconcile.Plan) bool {
	// Healthy Deployments alone do not prove the Services, CRDs and RBAC still exist.
	if c.GitOps == nil || len(d.Issues) > 0 || d.State.SystemUID != c.Cluster.Trust.SystemUID ||
		len(d.State.Machines) != len(c.Machines) || (d.State.Flux.Version != "" && d.State.Flux.Version != c.Cluster.Flux) {
		return false
	}
	for name := range c.Machines {
		if d.State.Machines[name].Phase != reconcile.Installed {
			return false
		}
	}
	for _, group := range [][]reconcile.Finding{p.Blockers, p.Changes} {
		for _, f := range group {
			if f.Target != "flux" || f.Code != "unknown" && f.Code != "repair-flux" {
				return false
			}
		}
	}
	return true
}

func (live liveSession) reconcileControllers(ctx context.Context, cmd command, c intent.Config, access observe.Access, d observe.Discovery, p reconcile.Plan) (observe.Discovery, reconcile.Plan, *controllers.Result) {
	cmd.step("Checking Flux controller installation")
	authorize := func(config intent.Config, _ []string) bool {
		return !cmd.planOnly && config.Cluster.Trust == c.Cluster.Trust && live.source.Verify(ctx) == nil
	}
	result, err := controllers.Run(ctx, c, controllers.Options{
		Access: access, Helm: c.Charts != "", PlanOnly: cmd.planOnly, Authorize: authorize, Step: cmd.step, Detail: cmd.detail,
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
