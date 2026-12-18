package delivery

import (
	"context"
	"errors"
	"time"

	"github.com/theking90000/chomage/applications/flux"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/integrations/gitaccess"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

type Result struct {
	Revision string   `json:"revision,omitempty"`
	Proposed []string `json:"proposed,omitempty"`
	Applied  []string `json:"applied,omitempty"`
	Pending  string   `json:"pending,omitempty"`
	Verified bool     `json:"verified"`
}

// Confirm is a one-run prompt for an ungranted binding or a local Git
// publication. Neither a restored credential nor Git can authorize a write.
type Confirm func(config intent.Config, revision string, changes []string) bool

// Run reconciles the initial Flux binding. Application Health and rollout
// policies belong to Flux and the applications themselves.
func Run(ctx context.Context, c intent.Config, path string, state reconcile.State, planOnly bool, confirm Confirm) (Result, error) {
	return RunWithProfile(ctx, c, path, state, planOnly, confirm, "")
}

func RunWithProfile(ctx context.Context, c intent.Config, path string, state reconcile.State, planOnly bool, confirm Confirm, dir string) (Result, error) {
	var out Result
	if c.GitOps == nil || !reconcile.Compare(c, state).Converged() {
		return out, errors.New("healthy verified platform required")
	}
	if len(c.Applications) > 0 && c.Charts == "" {
		return out, errors.New("set Cluster.spec.charts to the trusted chart repository for these applications")
	}
	var a approval
	var err error
	if dir != "" {
		a, err = loadApproval(c, dir)
	} else {
		a, err = acquire(c)
	}
	if err != nil {
		return out, err
	}
	defer a.close()
	var access observe.Access
	if dir != "" {
		access, err = observe.InDirectory(c, dir)
	} else {
		access, err = observe.Credentials(c)
	}
	if err != nil {
		return out, err
	}
	k := client{access: access, config: c, approval: a}
	repo, err := gitaccess.OpenCheckout(ctx, path, c)
	if err != nil {
		return out, err
	}
	remote := gitaccess.Remote{Directory: repo.Directory(), Profile: a.configDir, URL: c.GitOps.Repository}
	previous, err := remote.Head(ctx)
	if err != nil {
		return out, err
	}
	ahead, err := repo.Ahead(ctx, previous)
	if err != nil {
		return out, err
	}
	out.Revision = repo.Revision()
	if err = k.checkUID(ctx); err != nil {
		return out, err
	}
	objects := flux.BindingResources(c, a.identity, a.knownHosts)
	changes, err := k.inspectAll(ctx, objects)
	if err != nil {
		return out, err
	}
	if ahead {
		out.Proposed = append(out.Proposed, "push committed main from "+previous+" to "+repo.Revision())
	}
	for _, ch := range changes {
		op := "repair"
		if ch.create {
			op = "create"
		}
		out.Proposed = append(out.Proposed, op+" "+ch.object.Kind+" "+ch.object.Metadata.Name)
	}
	if len(out.Proposed) > 0 && planOnly {
		return out, nil
	}
	if ahead || len(changes) > 0 && a.readOnly {
		if confirm == nil || !confirm(c, repo.Revision(), out.Proposed) {
			return out, errors.New("changes require interactive approval or publication by the operator")
		}
		if len(changes) > 0 && a.readOnly {
			a, err = a.authorizedOnce(c)
			if err != nil {
				return out, err
			}
			k.approval = a
		}
	}
	if err = repo.Clean(ctx, c); err != nil {
		return out, err
	}
	if ahead {
		if err = k.checkUID(ctx); err != nil {
			return out, err
		}
		if err = remote.Publish(ctx, previous, repo.Revision(), false); err != nil {
			return out, err
		}
		out.Applied = append(out.Applied, "published main with the bootstrap writer")
	}
	head := repo.Revision()
	for _, ch := range changes {
		if err = repo.Clean(ctx, c); err != nil {
			return out, err
		}
		if current, e := remote.Head(ctx); e != nil || current != head {
			return out, errors.New("remote revision changed before binding, rerun bootstrap")
		}
		if err = k.apply(ctx, ch); err != nil {
			return out, err
		}
		out.Applied = append(out.Applied, "verified "+ch.object.Kind+" "+ch.object.Metadata.Name)
	}
	if current, e := remote.Head(ctx); e != nil || current != head {
		return out, errors.New("main changed before verification")
	}
	// Do not annotate Flux objects to trigger reconciliation. Verify the commit
	// observed by the controllers without assuming anything about the workloads.
	for {
		out.Pending, err = k.postconditions(ctx, head)
		if err != nil {
			return out, err
		}
		if out.Pending == "" {
			if err = repo.Clean(ctx, c); err != nil {
				return out, err
			}
			if current, e := remote.Head(ctx); e != nil || current != head {
				return out, errors.New("remote main changed during verification")
			}
			out.Verified = true
			return out, nil
		}
		if planOnly {
			return out, nil
		}
		select {
		case <-ctx.Done():
			return out, errors.New("convergence interrupted, rerun bootstrap")
		case <-time.After(5 * time.Second):
		}
	}
}

func current(live map[string]any, kind, revision string) bool {
	status := child(live, "status")
	generation, _ := child(live, "metadata")["generation"].(float64)
	if generation < 1 || status["observedGeneration"] != generation {
		return false
	}
	conditions, _ := status["conditions"].([]any)
	ready := false
	for _, item := range conditions {
		condition, _ := item.(map[string]any)
		if condition["type"] == "Ready" && condition["status"] == "True" && condition["observedGeneration"] == generation {
			ready = true
		}
	}
	if !ready {
		return false
	}
	if kind == "GitRepository" {
		return field(status, "artifact", "revision") == revision
	}
	return field(status, "lastAppliedRevision") == revision
}
func (k client) postconditions(ctx context.Context, oid string) (string, error) {
	g := k.config.GitOps
	revision := g.Branch + "@sha1:" + oid
	if len(oid) == 64 {
		revision = g.Branch + "@sha256:" + oid
	}
	for _, binding := range []struct{ api, kind string }{{"source.toolkit.fluxcd.io/v1", "GitRepository"}, {"kustomize.toolkit.fluxcd.io/v1", "Kustomization"}} {
		o := kubernetes.Resource(binding.api, binding.kind, g.SyncNamespace, flux.Binding, nil)
		live, err := k.get(ctx, o)
		if err != nil {
			return "", err
		}
		if !current(live, o.Kind, revision) {
			return "waiting for " + o.Kind + " at the published revision", nil
		}
	}
	return "", nil
}
