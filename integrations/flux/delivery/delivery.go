package delivery

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/distribution"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

type Result struct {
	Credentials  []CredentialStatus `json:"credentials,omitempty"`
	Revision     string             `json:"revision,omitempty"`
	Proposed     []string           `json:"proposed,omitempty"`
	Applied      []string           `json:"applied,omitempty"`
	Pending      string             `json:"pending,omitempty"`
	Verified     bool               `json:"verified"`
	Components   []ComponentStatus  `json:"components,omitempty"`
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
	ProjectOpaque      func(string, coreapi.KeyDelivery, func([]byte) error) error
	Approve            func(context.Context, string) error
	Bundle             BundleCheck
	Runtime            string
	Reader, KnownHosts []byte
	PlanOnly           bool
	Step               func(string)
	Detail             func(string)
	Access             observe.Access
	ClusterWriter      []byte
	RegistryAuth       map[string][]byte
	OperatorIdentity   []byte
}

func Reconcile(ctx context.Context, c instance.Config, source Source, state reconcile.State, options Options) (Result, error) {
	planOnly := options.PlanOnly
	step := options.Step
	if step == nil {
		step = func(string) {}
	}
	detail := options.Detail
	if detail == nil {
		detail = func(string) {}
	}
	var out Result
	if c.GitOps == nil || !reconcile.Compare(c, state).Converged() {
		return out, errors.New("healthy verified platform required")
	}
	if err := c.DeliveryPrerequisites(); err != nil {
		return out, err
	}
	if !validScope(c) {
		return out, errors.New("invalid or noncanonical delivery scope")
	}
	if source == nil || source.Revision() == "" {
		return out, errors.New("verified instance revision required")
	}
	if len(options.OperatorIdentity) == 0 {
		return out, errors.New("operator identity required")
	}
	if distribution.Includes("editor") && (len(options.ClusterWriter) == 0 || bytes.Equal(options.ClusterWriter, options.Reader)) {
		return out, errors.New("the editor requires a cluster Git writer distinct from the Flux reader")
	}
	for _, registry := range c.Registries {
		if ref := registry.Credential; ref != "" && len(options.RegistryAuth[ref]) == 0 {
			return out, errors.New("missing package registry login")
		}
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
	k := client{approve: options.Approve, charts: map[string]map[string]string{}, upstream: map[string][][]byte{},
		operatorIdentity: options.OperatorIdentity, clusterWriter: options.ClusterWriter, registryAuth: options.RegistryAuth, access: options.Access, config: c, credentials: creds,
		revision: out.Revision, verifyRevision: source.Clean, verifySource: source.Verify}
	k.reportComponents = out.componentReporter(step)
	k.projectOpaque = options.ProjectOpaque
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
	detail(fmt.Sprintf("Inspecting %d GitOps resources", len(objects)))
	observed, err := k.readAll(ctx, objects)
	if err != nil {
		return out, err
	}
	detail("Checking GitOps ownership and bindings")
	changes, err := k.planInventory(ctx, objects, observed)
	if err != nil {
		return out, err
	}
	platform := observedPlatform(objects, observed)
	applied := platform.applied(c)
	var bundleErr error
	if applied {
		// A proven mismatch cannot be fixed by applying more grants or
		// waiting for the instance repository to catch up.
		if state := platformInventory(platform.sync, field(platform.source, "status", "artifact", "revision")); state.stop != "" {
			bundleErr = state
		}
	} else {
		bundleErr = options.Bundle.Check(ctx, c, k.registryAuth, k.checkSource, step)
	}
	if bundleErr != nil {
		// Taking back control of deployment must remain possible while
		// the old pin is broken. Never activate a new grant in this case.
		changes = platformRevocations(c, changes)
	}
	for _, ch := range changes {
		out.Proposed = append(out.Proposed, ch.description())
	}
	// An obsolete consumer must stop even when Flux or its successor is
	// waiting for an API. No new delivery can start during a withdrawal.
	if err := k.withdrawSupersededConsumers(ctx, planOnly, &out); err != nil || out.Pending != "" {
		return out, err
	}
	if planOnly && bundleErr == nil {
		if err := k.reconcileAccess(ctx, true, &out); err != nil {
			return out, err
		}
		if err := k.reconcileUpstream(ctx, true, &out); err != nil {
			return out, err
		}
		if err := k.reconcileCredentials(ctx, true, &out); err != nil {
			return out, err
		}
		// New approvals and grants can be the reason an Application is blocked.
		// Show that observation alongside the proposed bootstrap changes.
		if len(out.Proposed) > 0 || out.Pending != "" {
			out.Applications = k.applicationHealth(ctx)
			if applied {
				state, err := k.bundleStatus(ctx, platform.source, platform.schemas, platform.sync)
				if err != nil {
					return out, err
				}
				if state.stop != "" {
					return out, state
				}
			}
			return out, nil
		}
	}
	if !planOnly && len(changes) > 0 {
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
	if bundleErr != nil {
		return out, bundleErr
	}
	// Do not annotate Flux objects to trigger reconciliation. Verify the commit
	// observed by the controllers without assuming anything about the workloads.
	step("Verifying Flux resources and applied revision")
	last := ""
	poll := 500 * time.Millisecond
	for {
		state, err := k.verifyObserved(ctx, objects, observed)
		observed = nil
		if err != nil {
			return out, err
		}
		if state.message == "" {
			// Observe identities and permissions after Flux has applied this
			// revision. Never reuse a grant plan across a controller wait.
			if !planOnly {
				detail("Checking access grants and status")
				if err = k.reconcileAccess(ctx, false, &out); err != nil {
					return out, err
				}
				// A dependent release can still be waiting for this API.
				if err = k.reconcileUpstream(ctx, false, &out); err != nil || out.Pending != "" {
					return out, err
				}
				if err = k.reconcileCredentials(ctx, false, &out); err != nil || out.Pending != "" {
					return out, err
				}
				if err = k.recordAccessStatus(ctx); err != nil {
					return out, err
				}
			}
			detail("Rechecking local and remote main")
			if err = k.checkSource(ctx); err != nil {
				return out, err
			}
			out.Verified = true
			out.Applications = k.applicationHealth(ctx)
			return out, nil
		}
		// An upgrade may supply the very API the extension sync is waiting
		// for. Withhold all new grants until the published revision is applied.
		if !planOnly {
			if err := k.withdrawReplacedRuntime(ctx, &out); err != nil {
				return out, err
			}
			if out.Pending != "" {
				return out, nil
			}
		}
		// Poll only the delivery chain. A final full inventory must still
		// pass before convergence.
		var chain []kubernetes.Object
		for _, o := range objects {
			if fluxKind(o.Kind) {
				chain = append(chain, o)
			}
		}
		for state.message != "" {
			if planOnly || state.stop != "" {
				out.Pending, err = state.progress()
				return out, err
			}
			if state.message != last {
				step(state.message)
				last = state.message
			}
			select {
			case <-ctx.Done():
				return out, deliveryState{"convergence interrupted while " + state.message + ", rerun chomage", unknown}
			case <-time.After(poll):
				// A scheduled refresh can briefly interrupt an otherwise ready
				// chain. Back off to the normal interval for longer rollouts.
				poll = min(2*poll, 5*time.Second)
			}
			live, err := k.readAll(ctx, chain)
			if err != nil {
				return out, err
			}
			state, err = k.readiness(ctx, chain, live, false)
			if err != nil {
				return out, err
			}
		}
	}
}

// deliveryGroups decides the complete order before any write. Resources of
// the same kind can proceed together, except for the syncs and grants that
// activate them. Revocations stay with the ordinary RoleBindings.
func deliveryGroups(changes []action) ([][]action, error) {
	kinds := []string{
		"Namespace", "ConfigMap", "ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding",
		"ServiceAccount", "Role", "RoleBinding", "ClusterRole", "ClusterRoleBinding",
		"Secret", "GitRepository", "OCIRepository",
	}
	groups := make([][]action, len(kinds))
	var platform, instance, access, delegation []action
	for _, a := range changes {
		switch {
		case a.object.Kind == "Kustomization" && (a.object.Metadata.Name == coreapi.PlatformSource || a.object.Metadata.Name == coreapi.CRDSource):
			platform = append(platform, a)
		case a.object.Kind == "Kustomization":
			instance = append(instance, a)
		case a.upgrade && a.object.Kind == "Role":
			access = append(access, a)
		case a.grantsSelfUpdate():
			delegation = append(delegation, a)
		default:
			i := slices.Index(kinds, a.object.Kind)
			if i < 0 {
				return nil, fmt.Errorf("unknown GitOps dependency for %s", a.object.Kind)
			}
			groups[i] = append(groups[i], a)
		}
	}
	groups = append(groups, platform, instance, access, delegation)
	return slices.DeleteFunc(groups, func(group []action) bool { return len(group) == 0 }), nil
}

// Every group finishes and verifies its writes before dependents start.
func (k client) applyChanges(ctx context.Context, changes []action, detail func(string), out *Result) error {
	groups, err := deliveryGroups(changes)
	if err != nil {
		return err
	}
	for _, group := range groups {
		if first := group[0]; first.requiresCurrentSources() {
			if detail != nil {
				detail("Checking the Flux revision before " + first.object.Kind + " reconciliation")
			}
			if err := k.awaitSources(ctx, first); err != nil {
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
