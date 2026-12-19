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
)

type Result struct {
	Revision string   `json:"revision,omitempty"`
	Proposed []string `json:"proposed,omitempty"`
	Applied  []string `json:"applied,omitempty"`
	Pending  string   `json:"pending,omitempty"`
	Verified bool     `json:"verified"`
}

// Confirm revalidates the authorization for this exact revision and
// platform. The CLI supplies the verified Git source, without a second UI.
type Confirm func(config intent.Config, revision string, changes []string) bool

// Run reconciles the initial Flux binding. Application Health and rollout
// policies belong to Flux and the applications themselves.
func Run(ctx context.Context, c intent.Config, path string, state reconcile.State, planOnly bool, confirm Confirm) (Result, error) {
	return RunWithProfile(ctx, c, path, state, planOnly, confirm, "")
}

func RunWithProfile(ctx context.Context, c intent.Config, path string, state reconcile.State, planOnly bool, confirm Confirm, dir string) (Result, error) {
	return Reconcile(ctx, c, path, state, Options{PlanOnly: planOnly, Confirm: confirm, Profile: dir})
}

// Options carries an optional dedicated writer in memory. It must come
// from the unlocked instance, never from a publisher credential or Git.
type Options struct {
	// Desired is the exact Git resource set. The resolved Config also has
	// ephemeral API and hardware observations which never belong in Git.
	Desired          *intent.Config
	Revision         string
	Profile          string
	Confirm          Confirm
	PlanOnly         bool
	RepositoryWriter []byte
}

func Reconcile(ctx context.Context, c intent.Config, path string, state reconcile.State, options Options) (Result, error) {
	dir, planOnly, confirm := options.Profile, options.PlanOnly, options.Confirm
	var out Result
	if c.GitOps == nil || !reconcile.Compare(c, state).Converged() {
		return out, errors.New("healthy verified platform required")
	}
	if len(c.Applications) > 0 && c.Charts == "" {
		return out, errors.New("set Cluster.spec.charts to the trusted chart repository for these applications")
	}
	if err := flux.CheckRepositoryClient(c); err != nil {
		return out, err
	}
	if !validScope(c) {
		return out, errors.New("invalid or noncanonical delivery scope")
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
	desired := c
	if options.Desired != nil {
		desired = *options.Desired
	}
	repo, err := gitaccess.OpenCheckout(ctx, path, desired)
	if err != nil {
		return out, err
	}
	if options.Desired != nil && repo.Revision() != options.Revision {
		return out, errors.New("source revision changed before reconciliation")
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
	k.revision = out.Revision
	if err = k.checkUID(ctx); err != nil {
		return out, err
	}
	objects := flux.BindingResources(c, a.identity, a.knownHosts)
	changes, err := k.inspectAll(ctx, objects)
	if err != nil {
		return out, err
	}
	isolated, err := k.planRepository(ctx, options.RepositoryWriter, state)
	if err != nil {
		return out, err
	}
	if ahead {
		out.Proposed = append(out.Proposed, "push committed main from "+previous+" to "+repo.Revision())
	}
	for _, ch := range changes {
		out.Proposed = append(out.Proposed, ch.description())
	}
	if planOnly {
		out.Proposed = append(out.Proposed, isolated.summary...)
		if len(out.Proposed) > 0 {
			return out, nil
		}
	}
	if ahead {
		return out, errors.New("publish main through the Git diff review before applying the binding")
	}
	if err = k.authorize(false, changes, out.Proposed, confirm); err != nil {
		return out, err
	}
	if err = repo.Clean(ctx, desired); err != nil {
		return out, err
	}
	head := repo.Revision()
	k.verifyRevision = func(ctx context.Context) error {
		if err := repo.Clean(ctx, desired); err != nil {
			return err
		}
		if err := k.approval.checkFiles(); err != nil {
			return err
		}
		if current, e := remote.Head(ctx); e != nil || current != head {
			return errors.New("remote revision changed before binding, rerun bootstrap")
		}
		return nil
	}
	for _, ch := range changes {
		if ch.upgrade {
			if err = k.awaitSources(ctx, ch); err != nil {
				return out, err
			}
		}
		if err = k.apply(ctx, ch); err != nil {
			if errors.Is(err, errSourcePending) {
				out.Pending = errSourcePending.Error()
				return out, nil
			}
			return out, err
		}
		out.Applied = append(out.Applied, "verified "+ch.description())
	}
	if err = k.verifyRevision(ctx); err != nil {
		return out, err
	}
	// Do not annotate Flux objects to trigger reconciliation. Verify the commit
	// observed by the controllers without assuming anything about the workloads.
	for {
		out.Pending, err = k.postconditions(ctx, head)
		if err != nil {
			return out, err
		}
		if out.Pending == "" {
			if err = k.verifyRevision(ctx); err != nil {
				return out, err
			}
			if err = k.deliverRepository(ctx, isolated, confirm, planOnly, &out); err != nil || out.Pending != "" {
				return out, err
			}
			if err = k.verifyRevision(ctx); err != nil {
				return out, err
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
