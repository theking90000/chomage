package delivery

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

type Result struct {
	Revision     string             `json:"revision,omitempty"`
	Proposed     []string           `json:"proposed,omitempty"`
	Applied      []string           `json:"applied,omitempty"`
	Pending      string             `json:"pending,omitempty"`
	Verified     bool               `json:"verified"`
	Applications *ApplicationHealth `json:"applications,omitempty"`
}

// Source binds this session to the checkout already verified before discovery.
// Clean rechecks local files and HEAD. Verify also checks remote main.
type Source interface {
	Revision() string
	Clean(context.Context) error
	Verify(context.Context) error
}

// Credential projections are supplied by the unlocked instance in memory.
// The CLI's own Git publisher stays outside the delivery layer.
type Options struct {
	Runtime            string
	Reader, KnownHosts []byte
	PlanOnly           bool
	Step               func(string)
	Detail             func(string)
	Access             observe.Access
	ClusterWriter      []byte
	RegistryAuth       []byte
	OperatorIdentity   []byte
}

func Reconcile(ctx context.Context, c intent.Config, source Source, state reconcile.State, options Options) (Result, error) {
	planOnly := options.PlanOnly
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
	if source == nil || source.Revision() == "" {
		return out, errors.New("verified instance revision required")
	}
	if len(options.ClusterWriter) == 0 || bytes.Equal(options.ClusterWriter, options.Reader) || len(options.OperatorIdentity) == 0 {
		return out, errors.New("a distinct cluster Git writer and operator identity are required")
	}
	if (c.PullRegistry().Credential != "") != (len(options.RegistryAuth) > 0) {
		return out, errors.New("registry login does not match the selected Registry")
	}
	if err := options.Access.Recheck(c); err != nil {
		return out, err
	}
	creds, err := lockCredentials(c, options.Runtime, options.Reader, options.KnownHosts)
	if err != nil {
		return out, err
	}
	defer creds.close()
	out.Revision = source.Revision()
	k := client{operatorIdentity: options.OperatorIdentity, clusterWriter: options.ClusterWriter, registryAuth: options.RegistryAuth, access: options.Access, config: c, credentials: creds,
		revision: out.Revision, verifyRevision: source.Clean, verifySource: source.Verify}
	if err := k.bindScope(); err != nil {
		return out, err
	}
	if err := k.verifyRevision(ctx); err != nil {
		return out, err
	}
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
	if len(changes) > 0 {
		if err = k.checkSource(ctx); err != nil {
			return out, err
		}
		step(fmt.Sprintf("Reconciling %d GitOps resources", len(changes)))
		if err = k.applyChanges(ctx, changes, options.Detail, &out); err != nil {
			if errors.Is(err, errSourcePending) || errors.Is(err, errOperatorPending) {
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
		state, err := k.verifyObserved(ctx, objects, observed)
		out.Pending = state.pending
		observed = nil
		if err != nil {
			return out, err
		}
		if out.Pending == "" {
			if len(isolated.objects) > 0 {
				step("Checking repository application delivery")
			}
			if err = k.deliverRepository(ctx, isolated, planOnly, &out); err != nil || out.Pending != "" {
				return out, err
			}
			if err = k.checkSource(ctx); err != nil {
				return out, err
			}
			out.Verified = true
			out.Applications = k.applicationHealth(ctx)
			return out, nil
		}
		// Poll only the delivery chain. A final full inventory must still
		// pass before convergence or repository delegation.
		var chain []kubernetes.Object
		for _, o := range objects {
			if fluxKind(o.Kind) {
				chain = append(chain, o)
			}
		}
		for out.Pending != "" {
			if planOnly || state.stop {
				return out, nil
			}
			if out.Pending != last {
				step(out.Pending)
				last = out.Pending
			}
			select {
			case <-ctx.Done():
				return out, fmt.Errorf("convergence interrupted while %s, rerun chomage", out.Pending)
			case <-time.After(5 * time.Second):
			}
			live, err := k.readAll(ctx, chain)
			if err != nil {
				return out, err
			}
			state, err = k.readiness(ctx, chain, live, false)
			if err != nil {
				return out, err
			}
			out.Pending = state.pending
		}
	}
}

// Every group finishes and verifies its writes before dependents start.
// Flux must apply the selected revision before the operator can act on it.
func (k client) applyChanges(ctx context.Context, changes []action, detail func(string), out *Result) error {
	order := []string{"Namespace", "ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding", "ServiceAccount", "Role", "RoleBinding", "ClusterRole", "ClusterRoleBinding", "Secret", "GitRepository", "HelmRepository", "OCIRepository", "PlatformSync", "Kustomization", "ApplicationAccess", "GrantSelfUpdate"}
	groups := make([][]action, len(order))
	for _, a := range changes {
		rank := slices.Index(order, a.object.Kind)
		if rank < 0 {
			return fmt.Errorf("unknown GitOps dependency for %s", a.object.Kind)
		}
		if a.object.Kind == "Kustomization" && a.object.Metadata.Name == intent.PlatformSource {
			rank = slices.Index(order, "PlatformSync")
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
		if group[0].grantsSelfUpdate() && detail != nil {
			detail("Checking the Flux revision before " + group[0].object.Kind + " reconciliation")
		}
		if group[0].upgrade || group[0].grantsSelfUpdate() {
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
