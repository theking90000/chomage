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
	RegistryAuth       map[string][]byte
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
	if !validScope(c) {
		return out, errors.New("invalid or noncanonical delivery scope")
	}
	if source == nil || source.Revision() == "" {
		return out, errors.New("verified instance revision required")
	}
	if len(options.ClusterWriter) == 0 || bytes.Equal(options.ClusterWriter, options.Reader) || len(options.OperatorIdentity) == 0 {
		return out, errors.New("a distinct cluster Git writer and operator identity are required")
	}
	for _, app := range c.Applications {
		if ref := c.Registries[app.Package.Registry].Credential; ref != "" && len(options.RegistryAuth[ref]) == 0 {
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
	changes, err := k.planInventory(ctx, objects, observed)
	if err != nil {
		return out, err
	}
	var previous []string
	for i, o := range objects {
		if o.Kind == "Kustomization" && o.Metadata.Name == flux.Binding && observed[i] != nil {
			var ok bool
			previous, ok = flux.ProtectedApplications(child(observed[i], "spec")["patches"])
			if !ok {
				return out, errors.New("unverified editor client isolation")
			}
		}
	}
	clients, err := k.planClients(ctx, previous)
	if err != nil {
		return out, err
	}
	for _, p := range clients {
		for _, a := range p.remove {
			out.Proposed = append(out.Proposed, "remove "+key(a.object))
		}
	}
	for _, ch := range changes {
		out.Proposed = append(out.Proposed, ch.description())
	}
	for _, p := range clients {
		for _, a := range slices.Concat(p.install, p.grant) {
			out.Proposed = append(out.Proposed, a.description())
		}
	}
	if planOnly && len(out.Proposed) > 0 {
		return out, nil
	}
	for _, p := range clients {
		if len(p.remove) == 0 {
			continue
		}
		if err = k.checkSource(ctx); err != nil {
			return out, err
		}
		for _, a := range p.remove {
			if err = k.withdraw(ctx, a); err != nil {
				return out, err
			}
			out.Applied = append(out.Applied, "removed "+key(a.object))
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
		observed = nil
		if err != nil {
			return out, err
		}
		if state.message == "" {
			if err = k.checkSource(ctx); err != nil {
				return out, err
			}
			for _, p := range clients {
				if p.pin == "" {
					continue
				}
				if err = k.activateClient(ctx, p, planOnly, step, &out); err != nil || out.Pending != "" {
					return out, err
				}
			}
			out.Verified = true
			out.Applications = k.applicationHealth(ctx)
			return out, nil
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
		}
	}
}

// deliveryGroups decides the complete order before any write. Resources of
// the same kind can proceed together, except for the syncs and grants that
// activate them. Revocations stay with the ordinary RoleBindings.
func deliveryGroups(changes []action) ([][]action, error) {
	kinds := []string{
		"Namespace", "ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding",
		"ServiceAccount", "Role", "RoleBinding", "ClusterRole", "ClusterRoleBinding",
		"ConfigMap", "Secret", "GitRepository", "HelmRepository", "OCIRepository",
	}
	groups := make([][]action, len(kinds))
	var platform, instance, access, delegation []action
	for _, a := range changes {
		switch {
		case a.object.Kind == "Kustomization" && a.object.Metadata.Name == intent.PlatformSource:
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
