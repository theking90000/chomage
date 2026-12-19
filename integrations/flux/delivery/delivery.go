package delivery

import (
	"bytes"
	"context"
	"errors"
	"fmt"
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

// Credential projections are supplied by the unlocked instance in memory.
// The CLI's own Git publisher stays outside the delivery layer.
type Options struct {
	// Desired is the exact Git resource set. The resolved Config also has
	// ephemeral API and hardware observations which never belong in Git.
	Desired          *intent.Config
	Revision         string
	Profile          string
	Confirm          Confirm
	PlanOnly         bool
	Step             func(string)
	ClusterWriter    []byte
	RegistryAuth     []byte
	OperatorIdentity []byte
}

func Reconcile(ctx context.Context, c intent.Config, path string, state reconcile.State, options Options) (Result, error) {
	dir, planOnly, confirm := options.Profile, options.PlanOnly, options.Confirm
	step := options.Step
	if step == nil {
		step = func(string) {}
	}
	var out Result
	if c.GitOps == nil || !reconcile.Compare(c, state).Converged() {
		return out, errors.New("healthy verified platform required")
	}
	if err := c.DeliveryPrerequisites(); err != nil {
		return out, err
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
	if options.Desired != nil && (len(options.ClusterWriter) == 0 || bytes.Equal(options.ClusterWriter, a.identity)) {
		return out, errors.New("a distinct cluster Git writer is required")
	}
	if (c.PullRegistry().Credential != "") != (len(options.RegistryAuth) > 0) {
		return out, errors.New("registry login does not match the selected Registry")
	}
	var access observe.Access
	if dir != "" {
		access, err = observe.InDirectory(c, dir)
	} else {
		access, err = observe.Credentials(c)
	}
	if err != nil {
		return out, err
	}
	k := client{operatorIdentity: options.OperatorIdentity, clusterWriter: options.ClusterWriter, registryAuth: options.RegistryAuth, access: access, config: c, approval: a}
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
	head := repo.Revision()
	checkRemote := func(ctx context.Context) error {
		step("Rechecking remote main")
		current, err := remote.Head(ctx)
		if err != nil {
			return err
		}
		if current != head {
			if current == "" {
				return errors.New("remote main is missing")
			}
			return fmt.Errorf("expected main %.12s, remote main is %.12s, synchronize the checkout", head, current)
		}
		return nil
	}
	// The CLI verified this exact revision before discovery. Standalone
	// callers still need the initial check. Every write and final success
	// independently verify the remote, even after a long readiness wait.
	if options.Desired == nil {
		if err := checkRemote(ctx); err != nil {
			return out, err
		}
	}
	out.Revision = repo.Revision()
	k.revision = out.Revision
	step("Comparing GitOps resources with Kubernetes")
	if err = k.checkUID(ctx); err != nil {
		return out, err
	}
	objects := k.desired()
	changes, err := k.inspectAll(ctx, objects)
	if err != nil {
		return out, err
	}
	var delegated []byte
	if _, app, ok := c.RepositoryClient(); ok && app.Repository.Access == "write" {
		delegated = options.ClusterWriter
	}
	isolated, err := k.planRepository(ctx, delegated, state)
	if err != nil {
		return out, err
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
	if err = k.authorize(false, changes, out.Proposed, confirm); err != nil {
		return out, err
	}
	if err = repo.Clean(ctx, desired); err != nil {
		return out, err
	}
	k.verifyRevision = func(ctx context.Context) error {
		if err := repo.Clean(ctx, desired); err != nil {
			return err
		}
		if err := k.approval.checkFiles(); err != nil {
			return err
		}
		return checkRemote(ctx)
	}
	for _, ch := range changes {
		step("Reconciling " + ch.object.Kind)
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
	if len(changes) > 0 {
		if err = k.verifyRevision(ctx); err != nil {
			return out, err
		}
	}
	// Do not annotate Flux objects to trigger reconciliation. Verify the commit
	// observed by the controllers without assuming anything about the workloads.
	for {
		step("Verifying Flux resources and applied revision")
		out.Pending, err = k.postconditions(ctx, head)
		if err != nil {
			return out, err
		}
		if out.Pending == "" {
			step("Checking repository application delivery")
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
		step(out.Pending + " (retry in 5s)")
		select {
		case <-ctx.Done():
			return out, errors.New("convergence interrupted, rerun bootstrap")
		case <-time.After(5 * time.Second):
		}
	}
}
