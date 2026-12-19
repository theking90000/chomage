package main

import (
	"context"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/installation"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/infrastructure/machines/peering"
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

func ensureControllers(ctx context.Context, c intent.Config, access observe.Access, source installation.Source, planOnly bool, step, detail func(string)) (controllers.Result, error) {
	authorize := func(config intent.Config, _ []string) bool {
		return !planOnly && config.Cluster.Trust == c.Cluster.Trust && source.Verify(ctx) == nil
	}
	return controllers.Run(ctx, c, controllers.Options{
		Access: access, Helm: c.Charts != "", PlanOnly: planOnly, Authorize: authorize, Step: step, Detail: detail,
	})
}

func observePlatform(ctx context.Context, c intent.Config, source installation.Source, session *profile.Session, access observe.Access, planOnly bool, step, detail func(string)) (observe.Discovery, reconcile.Plan, *controllers.Result, error) {
	step("Checking Talos, etcd, Kubernetes and Flux health")
	d, err := access.Live(ctx, c)
	if err != nil {
		return d, reconcile.Plan{}, nil, err
	}
	p := compare(c, d)
	d, p, err = reconcileNetwork(ctx, c, source, session, access, d, p, planOnly, step)
	if err != nil {
		return d, p, nil, err
	}
	if !controllerCandidate(c, d, p) {
		return d, p, nil, nil
	}
	dns, err := readDNS(ctx, access.Kubernetes)
	if err != nil {
		return d, p, nil, err
	}
	control := needsControlPlaneRequests(d)
	if control || dns.action() != "" {
		const controlChange = "Set Talos memory requests to 384Mi for API server, 128Mi for controller manager and 48Mi for scheduler"
		if planOnly {
			if control {
				p.Change("controlplane", "memory", controlChange)
			}
			if dns.failed && dns.memory == "32Mi" {
				p.Block("coredns", "rollout", errDNSRollout.Error())
			} else if dns.action() != "" {
				p.Change("coredns", "memory", dns.action())
			}
			return d, p, nil, nil
		}
		if control {
			step(controlChange)
			if err = peering.ControlPlaneRequests(ctx, c, access, source.Verify); err != nil {
				return d, p, nil, err
			}
			step("Waiting for the control plane to recover")
			d, err = waitForControlPlane(ctx, c, access)
			if err != nil {
				return d, p, nil, err
			}
			p = compare(c, d)
			dns, err = readDNS(ctx, access.Kubernetes)
			if err != nil {
				return d, p, nil, err
			}
		}
		if dns.action() != "" {
			step(dns.action())
			if err = dns.reconcile(ctx, access.Kubernetes, source.Verify); err != nil {
				return d, p, nil, err
			}
			// Delivery capacity and health must reflect the new replicas.
			d, err = access.Live(ctx, c)
			if err != nil {
				return d, p, nil, err
			}
			p = compare(c, d)
			if !controllerCandidate(c, d, p) {
				return d, p, nil, nil
			}
		}
	}
	step("Checking Flux controller installation")
	result, err := ensureControllers(ctx, c, access, source, planOnly, step, detail)
	switch {
	case err != nil:
		p.Block("flux", "installation", err.Error())
	case result.Verified && len(result.Applied) == 0 && p.Converged():
		return d, p, nil, nil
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
		step("Rechecking platform health after Flux installation")
		if updated, e := access.Live(ctx, c); e != nil {
			p.Block("flux", "observation", e.Error())
		} else {
			d = updated
			p = compare(c, d)
		}
	}
	return d, p, &result, nil
}
