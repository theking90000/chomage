package delivery

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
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
	Detail           func(string)
	Access           *observe.Access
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
	if options.Access != nil {
		access = *options.Access
		err = access.Recheck(c)
	} else if dir != "" {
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
		if options.Detail != nil {
			options.Detail("Checking remote main")
		}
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
	// callers still need the initial check. Work against this snapshot until
	// the final remote check. Local edits invalidate each write group.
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
	if options.Detail != nil {
		options.Detail(fmt.Sprintf("Inspecting %d GitOps resources", len(objects)))
	}
	observed, err := k.readAll(ctx, objects)
	if err != nil {
		return out, err
	}
	changes, err := k.compareAll(ctx, objects, observed)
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
	k.verifyRevision = func(ctx context.Context) error {
		if err := repo.Clean(ctx, desired); err != nil {
			return err
		}
		return k.approval.checkFiles()
	}
	if len(changes) > 0 {
		step(fmt.Sprintf("Reconciling %d GitOps resources", len(changes)))
		if err = k.applyChanges(ctx, changes, options.Detail, &out); err != nil {
			if errors.Is(err, errSourcePending) || errors.Is(err, errOperatorPending) || errors.Is(err, errCRDPending) {
				out.Pending = err.Error()
				return out, nil
			}
			return out, err
		}
		observed = nil
	}
	// Do not annotate Flux objects to trigger reconciliation. Verify the commit
	// observed by the controllers without assuming anything about the workloads.
	step("Verifying Flux resources and applied revision")
	last := ""
	for {
		var waiting kubernetes.Object
		out.Pending, err = k.verifyObserved(ctx, objects, observed, &waiting)
		observed = nil
		if err != nil {
			return out, err
		}
		if out.Pending == "" {
			if len(isolated.objects) > 0 {
				step("Checking repository application delivery")
			}
			if err = k.deliverRepository(ctx, isolated, confirm, planOnly, &out); err != nil || out.Pending != "" {
				return out, err
			}
			if err = k.verifyRevision(ctx); err != nil {
				return out, err
			}
			if err = checkRemote(ctx); err != nil {
				return out, err
			}
			out.Verified = true
			return out, nil
		}
		// Poll only the first pending dependency. Once ready, recheck the
		// complete inventory before reporting convergence.
		for out.Pending != "" {
			if out.Pending == operatorPending || out.Pending == operatorStalled {
				if reason := k.operatorWait(ctx); reason != operatorPending {
					out.Pending = reason
				}
				if out.Pending != operatorPending {
					// Explicit scheduler or Helm failures need attention.
					return out, nil
				}
			}
			if planOnly {
				return out, nil
			}
			if out.Pending != last {
				step(out.Pending)
				last = out.Pending
			}
			select {
			case <-ctx.Done():
				return out, errors.New("convergence interrupted, rerun bootstrap")
			case <-time.After(5 * time.Second):
			}
			live, err := k.stable(ctx, waiting)
			if err != nil {
				return out, err
			}
			out.Pending, err = k.readiness([]kubernetes.Object{waiting}, []kubernetes.Fields{live}, nil)
			if err != nil {
				return out, err
			}
		}
	}
}

// Every group finishes and verifies its writes before dependents start.
// Flux must apply the selected revision before the operator can act on it.
func (k client) applyChanges(ctx context.Context, changes []action, detail func(string), out *Result) error {
	order := []string{"Namespace", "ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding", "ServiceAccount", "Role", "RoleBinding", "ClusterRole", "ClusterRoleBinding", "Secret", "GitRepository", "HelmRepository", "CRDSource", "CRDRelease", "Kustomization", "ApplicationAccess", "OCIRepository", "HelmRelease", "GrantSelfUpdate"}
	groups := make([][]action, len(order))
	for _, a := range changes {
		rank := slices.Index(order, a.object.Kind)
		if rank < 0 {
			return fmt.Errorf("unknown GitOps dependency for %s", a.object.Kind)
		}
		if a.object.Metadata.Namespace == flux.CRDs {
			switch a.object.Kind {
			case "OCIRepository":
				rank = slices.Index(order, "CRDSource")
			case "HelmRelease":
				rank = slices.Index(order, "CRDRelease")
			}
		}
		if a.grantsSelfUpdate() {
			rank = slices.Index(order, "GrantSelfUpdate")
		}
		if a.upgrade {
			rank = slices.Index(order, "ApplicationAccess")
		}
		groups[rank] = append(groups[rank], a)
	}
	for _, group := range groups {
		if len(group) == 0 {
			continue
		}
		if group[0].operatorRollout() && detail != nil {
			detail("Checking the Flux revision before " + group[0].object.Kind + " reconciliation")
		}
		if group[0].upgrade || group[0].operatorRollout() || group[0].object.Kind == "Kustomization" {
			if err := k.awaitSources(ctx, group[0]); err != nil {
				return err
			}
		}
		if detail != nil {
			for _, ch := range group {
				detail(ch.description())
			}
		}
		if err := k.applyGroup(ctx, group); err != nil {
			return err
		}
		for _, ch := range group {
			out.Applied = append(out.Applied, "verified "+ch.description())
		}
	}
	return nil
}
