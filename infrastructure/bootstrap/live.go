package main

import (
	"context"
	"errors"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/integrations/flux/controllers"
	"github.com/theking90000/chomage/integrations/gitaccess"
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
	if c.GitOps == nil || p.Converged() || len(d.Issues) > 0 || d.State.SystemUID != c.Cluster.Trust.SystemUID ||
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

func ensureControllers(ctx context.Context, c intent.Config, access observe.Access, path, dir string, planOnly bool) (controllers.Result, error) {
	repo, err := gitaccess.OpenCheckout(ctx, path, c)
	if err != nil {
		return controllers.Result{}, err
	}
	remote := gitaccess.Remote{Directory: repo.Directory(), Profile: dir, URL: c.GitOps.Repository}
	head, err := remote.Head(ctx)
	if err != nil {
		return controllers.Result{}, err
	}
	if _, err = repo.Ahead(ctx, head); err != nil {
		return controllers.Result{}, err
	}
	authorize := func(config intent.Config, ops []string) bool {
		if !confirmDelivery(config, repo.Revision(), ops) {
			return false
		}
		current, e := remote.Head(ctx)
		return e == nil && current == head && repo.Clean(ctx, c) == nil
	}
	return controllers.Run(ctx, c, controllers.Options{
		Access: access, Helm: c.Charts != "", PlanOnly: planOnly, Authorize: authorize,
	})
}

func observePlatform(ctx context.Context, c intent.Config, path, dir string, planOnly bool) (observe.Discovery, reconcile.Plan, *controllers.Result, error) {
	var access observe.Access
	var err error
	if dir != "" {
		access, err = observe.InDirectory(c, dir)
	} else if c.GitOps == nil {
		// An explicit, dedicated pair can observe an existing platform
		// before adoption. It never authorizes a Git or cluster write.
		access, err = observe.Credentials(c)
	} else {
		err = errors.New("verified Key resources are required for delivery")
	}
	if err != nil {
		return observe.Discovery{}, reconcile.Plan{}, nil, err
	}
	d, err := access.Live(ctx, c)
	if err != nil {
		return d, reconcile.Plan{}, nil, err
	}
	p := compare(c, d)
	if !controllerCandidate(c, d, p) {
		return d, p, nil, nil
	}
	result, err := ensureControllers(ctx, c, access, path, dir, planOnly)
	switch {
	case err != nil:
		p.Block("flux", "installation", err.Error())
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
		if updated, e := access.Live(ctx, c); e != nil {
			p.Block("flux", "observation", e.Error())
		} else {
			d = updated
			p = compare(c, d)
		}
	}
	return d, p, &result, nil
}
