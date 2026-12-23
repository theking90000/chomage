package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"time"

	"github.com/theking90000/chomage/applications/core/api"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

var errConcurrent = errors.New("resource changed concurrently, rerun bootstrap")

var errOperatorPending = errors.New("self-update grant withheld")

// Check the approved sources before either permission grant and again at dispatch.
func (a action) requiresCurrentSources() bool {
	return a.upgrade || a.grantsSelfUpdate()
}

// Only wait on reads. Flux may need a reconciliation interval to fetch a new revision.
func (k client) awaitSources(ctx context.Context, a action) error {
	grant := a.grantsSelfUpdate()
	limit := 5 * time.Minute
	if grant {
		limit = 2 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var sources []kubernetes.Object
	for _, o := range k.desired() {
		if o.Kind == "GitRepository" ||
			grant && (o.Kind == "Kustomization" || o.Kind == "OCIRepository") {
			sources = append(sources, o)
		}
	}
	for {
		if err := k.checkScope(); err != nil {
			return err
		}
		if err := k.checkUID(ctx); err != nil {
			return err
		}
		live, err := k.readAll(ctx, sources)
		if err != nil {
			return err
		}
		state, err := k.readiness(ctx, sources, live, grant)
		if err != nil || state.message == "" {
			return err
		}
		if state.stop != "" {
			return state
		}
		select {
		case <-ctx.Done():
			if grant && errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return fmt.Errorf("%w, %s", errOperatorPending, state.message)
			}
			return fmt.Errorf("%w while %s", ctx.Err(), state.message)
		case <-time.After(5 * time.Second):
		}
	}
}

func (k client) stable(ctx context.Context, o kubernetes.Object) (kubernetes.Fields, error) {
	live, err := k.get(ctx, o)
	if err != nil {
		return nil, err
	}
	if k.uids[key(o)] != field(live, "metadata", "uid") {
		return nil, errConcurrent
	}
	return live, nil
}

// Check the namespace and authority dependencies once per group. Before
// activation or a privilege expansion, revalidate the whole binding.
func (k client) dependencies(ctx context.Context, group []action) error {
	a := group[0]
	targets := make(map[string]kubernetes.Object, len(group))
	principals := map[string]bool{}
	var publisher string
	for _, ch := range group {
		targets[key(ch.object)] = ch.object
		if ch.create && ch.object.Kind == "RoleBinding" {
			principals[ch.object.Metadata.Name] = true
		}
		if ch.object.Kind == "ClusterRoleBinding" && coreapi.ValidPublisher(ch.object.Metadata.Name) {
			publisher = ch.object.Metadata.Name
		}
	}
	var dependencies []kubernetes.Object
	for _, o := range k.desired() {
		// The platform sync precedes the instance sync. Delegation comes last.
		if (a.object.Kind == "Kustomization" || a.upgrade) && (action{object: o}).grantsSelfUpdate() {
			continue
		}
		if a.object.Kind == "Kustomization" && (a.object.Metadata.Name == coreapi.CRDSource || a.object.Metadata.Name == coreapi.PlatformSource) && (o.Kind == "Kustomization" && (o.Metadata.Name == flux.Binding || o.Metadata.Name == flux.ExtensionBinding) || o.Metadata.Name == flux.Reconciler) {
			continue
		}
		if target, ok := targets[key(o)]; ok {
			if !reflect.DeepEqual(o, target) {
				return errConcurrent
			}
			delete(targets, key(o))
			continue
		}
		bindingTarget := principals[o.Metadata.Name] && (o.Kind == "Role" || o.Kind == "ServiceAccount")
		// Admission must already constrain every delegated identity before
		// either the local or cluster-wide grants can become effective.
		guard := a.object.Kind == "ClusterRoleBinding" || principals[flux.AccessController] || principals[flux.Operator]
		required := guard && (o.Kind == "ValidatingAdmissionPolicy" || o.Kind == "ValidatingAdmissionPolicyBinding" || o.Kind == "ConfigMap" && o.Metadata.Name == coreapi.RegistryApprovals)
		if a.object.Kind == "ClusterRoleBinding" && (o.Kind == "ClusterRole" || o.Kind == "ServiceAccount") {
			required = true
		}
		if principals[flux.Operator] {
			if o.Metadata.Name == flux.Operator && (o.Kind == "ValidatingAdmissionPolicy" || o.Kind == "ValidatingAdmissionPolicyBinding") ||
				o.Kind == "ConfigMap" && o.Metadata.Name == coreapi.RegistryApprovals {
				required = true
			}
		}
		// Recheck revocation even when the initial inventory was already
		// unbound. Never seed or advance a manual pin under a stale grant.
		if a.object.Kind == "OCIRepository" && !k.config.Cluster.Operator.SelfUpdate && o.Metadata.Name == flux.SelfUpdate && o.Kind == "RoleBinding" {
			required = true
		}
		if !required && !a.requiresCurrentSources() && !bindingTarget && a.object.Kind != "Kustomization" && o.Kind != "Namespace" {
			continue
		}
		dependencies = append(dependencies, o)
	}
	if len(targets) != 0 || k.uids == nil {
		return errConcurrent
	}
	observed, err := k.readAll(ctx, dependencies)
	if err != nil {
		return err
	}
	for i, o := range dependencies {
		live := observed[i]
		if k.uids[key(o)] != field(live, "metadata", "uid") {
			return errConcurrent
		}
		if live == nil && a.object.Kind == "Namespace" {
			continue
		}
		if remaining, err := compareObject(k.config, o, live); err != nil || remaining != nil {
			return errConcurrent
		}
		grantSource := a.grantsSelfUpdate() && (o.Kind == "GitRepository" || o.Kind == "Kustomization" && o.Metadata.Name == flux.Binding)
		upgradeSource := a.upgrade && o.Kind == "GitRepository"
		if (grantSource || upgradeSource) && !current(live, o.Kind, k.fluxRevision(k.revision)) {
			if state := fluxWait(live, k.fluxRevision(k.revision), o.Kind); state.stop != "" {
				return state
			}
			if grantSource {
				return fmt.Errorf("%w, %s no longer observes the published revision", errOperatorPending, o.Kind)
			}
			return errSourcePending
		}
	}
	// The same policy guards every publisher in this batch. Probe even
	// when an interrupted pass already persisted both admission objects.
	if publisher != "" {
		if err := k.verifyPublisherGuard(ctx, publisher); err != nil {
			return err
		}
	}
	if a.grantsSelfUpdate() {
		if _, state, err := k.liveDeclarations(ctx); err != nil {
			return err
		} else if state.stop != "" {
			return state
		} else if state.message != "" {
			return fmt.Errorf("%w, %s", errOperatorPending, state.message)
		}
		if err := k.verifySourceGuard(ctx); err != nil {
			return err
		}
	}
	if slices.ContainsFunc(group, action.provisionsEditorGit) {
		if err := k.checkSource(ctx); err != nil {
			return err
		}
		return k.guardBindings(ctx, group)
	}
	if a.requiresCurrentSources() || a.object.Kind == "ClusterRole" || a.object.Kind == "ClusterRoleBinding" || a.object.Kind == "Role" || a.create && (a.object.Kind == "RoleBinding" || a.object.Kind == "ServiceAccount") {
		return k.guardBindings(ctx, group)
	}
	return nil
}

func (k client) applyGroup(ctx context.Context, group []action) error {
	if err := k.checkScope(); err != nil {
		return err
	}
	// Recheck remote main after waiting for Flux and before expanding access.
	if group[0].requiresCurrentSources() || slices.ContainsFunc(group, func(ch action) bool {
		o := ch.object
		if coreapi.ValidPublisher(o.Metadata.Name) || ch.delegationReview() != "" {
			return true
		}
		return o.Metadata.Name == coreapi.DefinitionInstaller || o.Metadata.Name == flux.AccessController || o.Metadata.Name == flux.PermissionController || o.Metadata.Namespace == coreapi.DefaultSync && o.Metadata.Name == flux.Updater &&
			(o.Kind == "Role" || o.Kind == "RoleBinding")
	}) {
		if err := k.checkSource(ctx); err != nil {
			return err
		}
	}
	if err := k.dependencies(ctx, group); err != nil {
		return err
	}
	if err := k.checkDispatch(ctx); err != nil {
		return err
	}
	// Workers read the same identities. Publish receipts only after they stop.
	receipts := make([]string, len(group))
	err := kubernetes.Parallel(ctx, len(group), func(i int) error {
		a := group[i]
		worker := k
		worker.uids = maps.Clone(k.uids)
		err := worker.applyOnce(ctx, a)
		receipts[i] = worker.uids[key(a.object)]
		return err
	})
	for i, uid := range receipts {
		if uid != "" {
			k.uids[key(group[i].object)] = uid
		}
	}
	// A failed create may have reached the API. Only a fresh observation
	// can establish absence. Never replay a batch or a conditional patch.
	if len(group) == 1 && group[0].create && errors.Is(err, errRequest) && ctx.Err() == nil && k.uids[key(group[0].object)] == "" {
		if e := k.dependencies(ctx, group); e != nil {
			return e
		}
		if e := k.checkDispatch(ctx); e != nil {
			return e
		}
		if e := k.applyOnce(ctx, group[0]); e != nil {
			return fmt.Errorf("%v, recheck failed, %w", err, e)
		}
		return nil
	}
	return err
}

func (k client) applyOnce(ctx context.Context, a action) error {
	live, err := k.stable(ctx, a.object)
	if err != nil {
		return err
	}
	next, err := review(k.config, a.object, live)
	if err != nil {
		return err
	}
	if !a.create && (a.object.Kind == "OCIRepository" || a.object.Kind == "Kustomization") {
		// Flux status can advance between the plan and the guarded patch.
		if next == nil {
			return nil
		}
		if next.uid == a.uid && reflect.DeepEqual(next.patch[2:], a.patch[2:]) {
			a = *next
		}
	}
	if next == nil || !reflect.DeepEqual(a, *next) {
		return errConcurrent
	}
	if err := k.unusedGroups(ctx, a); err != nil {
		return err
	}
	// Fixing the overlapping policy may activate a standing delegation.
	// Require the same digest-only guard as for a new grant.
	if !a.create && a.object.Kind == "ValidatingAdmissionPolicy" && a.object.Metadata.Name == flux.DefinitionSourcePolicy {
		binding := kubernetes.Resource(rbac, "RoleBinding", coreapi.PlatformNamespace, flux.SelfUpdate, nil)
		grant, err := k.stable(ctx, binding)
		if err != nil {
			return err
		}
		if grant["subjects"] != nil {
			if err := k.verifySourceGuard(ctx); err != nil {
				return err
			}
		}
	}
	return k.write(ctx, a)
}

func (k client) checkDispatch(ctx context.Context) error {
	if k.verifyRevision == nil || k.verifySource == nil {
		return errConcurrent
	}
	if err := k.verifyRevision(ctx); err != nil {
		return err
	}
	return k.checkUID(ctx)
}

func (k client) write(ctx context.Context, a action) error {
	method, path := "POST", collection(a.object)
	var content any = a.object
	if !a.create {
		method = "PATCH"
		path += "/" + a.object.Metadata.Name
		content = a.patch
	}
	payload, err := json.Marshal(content)
	if err != nil {
		return errors.New("invalid platform object")
	}
	defer clear(payload)
	path += "?fieldManager=" + manager + "&fieldValidation=Strict"
	if err := k.checkScope(); err != nil {
		return err
	}
	b, err := k.call(ctx, method, path, payload)
	if err != nil {
		return fmt.Errorf("unconfirmed %s %s write, %w", a.object.Kind, a.object.Metadata.Name, err)
	}
	defer clear(b)
	var receipt kubernetes.Fields
	if json.Unmarshal(b, &receipt) != nil || !sameObject(a.object, receipt) {
		return errConcurrent
	}
	uid := field(receipt, "metadata", "uid")
	if !a.create && uid != a.uid {
		return errConcurrent
	}
	if changed, err := compareObject(k.config, a.object, receipt); err != nil || changed != nil {
		return fmt.Errorf("unconfirmed %s write, inspect before retrying", a.object.Kind)
	}
	k.uids[key(a.object)] = uid
	actual, err := k.stable(ctx, a.object)
	if err != nil {
		return err
	}
	remaining, err := compareObject(k.config, a.object, actual)
	if err != nil {
		return err
	}
	if remaining != nil {
		return fmt.Errorf("unconfirmed %s write, inspect before retrying", a.object.Kind)
	}
	return nil
}
