package main

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"

	rbac "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/catalog"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/flux/source"
	"github.com/theking90000/chomage/integrations/kubernetes/controller"
)

const apiPrefix = "chomage-api-"

func grantApp(name string) (string, bool) {
	if app, ok := strings.CutPrefix(name, coreapi.ReadPrefix); ok {
		return app, true
	}
	return strings.CutPrefix(name, apiPrefix)
}

type apiGrant struct {
	role    *rbac.Role
	binding *rbac.RoleBinding
}

func grantFor(instance, name, uid, publisher string) apiGrant {
	if app, ok := strings.CutPrefix(name, coreapi.ReadPrefix); ok {
		role, binding := coreapi.ReadGrant(instance, app, uid, publisher, nil)
		return apiGrant{role: role, binding: binding}
	}
	labels := map[string]string{flux.OwnerLabel: coreapi.WorkloadOwner, flux.InstanceLabel: instance}
	subject := rbac.Subject{Kind: "ServiceAccount", Namespace: coreapi.DefaultSync, Name: flux.ExtensionReconciler}
	if app, ok := grantApp(name); ok {
		labels[coreapi.ApplicationLabel] = app
		labels[coreapi.ApplicationUIDLabel] = uid
		if publisher != "" {
			labels[coreapi.PublisherLabel] = publisher
		}
		subject.Namespace = coreapi.ApplicationNamespace(app)
		subject.Name = coreapi.ApplicationAccount(uid)
	}
	meta := metav1.ObjectMeta{Name: name, Namespace: coreapi.DefaultWorkloads, Labels: labels}
	return apiGrant{role: &rbac.Role{ObjectMeta: meta}, binding: &rbac.RoleBinding{
		ObjectMeta: *meta.DeepCopy(), RoleRef: rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "Role", Name: name}, Subjects: []rbac.Subject{subject},
	}}
}

func syncRule(group, plural string) rbac.PolicyRule {
	return rbac.PolicyRule{APIGroups: []string{group}, Resources: []string{plural}, Verbs: []string{"get", "list", "watch", "create", "patch", "update", "delete"}}
}

func approvedPublisher(data map[string]string, pkg coreapi.Package, id string) bool {
	return coreapi.ValidPublisher(id) && data[id+".registry"] == pkg.Registry &&
		data[id+".url"] == "oci://"+data[pkg.Registry]+"/"+pkg.Name
}

// Flux writes declarations. Only the isolated provider can observe its own
// kinds and report status, and that grant belongs to one Application UID.
func desiredGrants(instance string, apps map[string]coreapi.Application, uids, approvals map[string]string, selected *catalog.Catalog) (map[string]apiGrant, error) {
	if selected == nil || !coreapi.UUID(instance) {
		return nil, errors.New("missing extension inventory")
	}
	result := map[string]apiGrant{}
	sync := grantFor(instance, flux.ExtensionReconciler, "", "")
	for _, d := range selected.ExternalDefinitions() {
		name := d.Owner
		a, ok := apps[name]
		if !ok || !coreapi.Name(name) || name == coreapi.PlatformName || !coreapi.UUID(uids[name]) {
			return nil, errors.New("unverified API provider")
		}
		g, plural := d.Spec.Group, d.Spec.Names.Plural
		publisher := ""
		if catalog.DelegatableGroup(g) {
			publisher = approvals[coreapi.GroupApprovalPrefix+g]
			if !approvedPublisher(approvals, a.Package, publisher) {
				return nil, errors.New("unapproved API publisher")
			}
		}
		sync.role.Rules = append(sync.role.Rules, syncRule(g, plural))
		if a.Namespace != coreapi.IsolatedNamespace {
			continue
		}
		id := apiPrefix + name
		grant, ok := result[id]
		if !ok {
			grant = grantFor(instance, id, uids[name], publisher)
			result[id] = grant
		} else if grant.role.Labels[coreapi.PublisherLabel] != publisher {
			return nil, errors.New("inconsistent API publisher")
		}
		grant.role.Rules = append(grant.role.Rules, rbac.PolicyRule{APIGroups: []string{g}, Resources: []string{plural}, Verbs: []string{"get", "list", "watch"}})
		if sub := d.Spec.Versions[0].Subresources; sub != nil && sub.Status != nil {
			grant.role.Rules = append(grant.role.Rules, rbac.PolicyRule{APIGroups: []string{g}, Resources: []string{plural + "/status"}, Verbs: []string{"get", "patch", "update"}})
		}
	}
	if len(sync.role.Rules) > 0 {
		result[flux.ExtensionReconciler] = sync
	}
	return result, nil
}

// A second binding to a managed Role would inherit all its future changes.
// Check the entire namespace before updating or recreating a grant.
func observedGrants(ctx context.Context, live client.Reader, instance string) (map[string]apiGrant, error) {
	var roles rbac.RoleList
	var bindings rbac.RoleBindingList
	if err := live.List(ctx, &roles, client.InNamespace(coreapi.DefaultWorkloads)); err != nil {
		return nil, err
	}
	if err := live.List(ctx, &bindings, client.InNamespace(coreapi.DefaultWorkloads)); err != nil {
		return nil, err
	}
	if roles.Continue != "" || bindings.Continue != "" || roles.RemainingItemCount != nil && *roles.RemainingItemCount != 0 || bindings.RemainingItemCount != nil && *bindings.RemainingItemCount != 0 {
		return nil, errors.New("incomplete grant inventory")
	}
	managed := func(name string) bool {
		return name == flux.ExtensionReconciler || strings.HasPrefix(name, apiPrefix) || strings.HasPrefix(name, coreapi.ReadPrefix)
	}
	verified := func(m metav1.ObjectMeta) bool {
		uid := m.Labels[coreapi.ApplicationUIDLabel]
		if app, ok := grantApp(m.Name); ok && (!coreapi.Name(app) || app == coreapi.PlatformName || !coreapi.UUID(uid)) {
			return false
		}
		publisher := m.Labels[coreapi.PublisherLabel]
		if strings.HasPrefix(m.Name, coreapi.ReadPrefix) {
			publisher = m.Labels[coreapi.RegistryLabel]
			if !coreapi.Name(publisher) {
				return false
			}
		} else if publisher != "" && !coreapi.ValidPublisher(publisher) {
			return false
		}
		return m.Namespace == coreapi.DefaultWorkloads && m.UID != "" && m.ResourceVersion != "" && m.DeletionTimestamp == nil && len(m.OwnerReferences) == 0 && maps.Equal(m.Labels, grantFor(instance, m.Name, uid, publisher).role.Labels)
	}
	result := map[string]apiGrant{}
	for i := range roles.Items {
		r := &roles.Items[i]
		if !managed(r.Name) {
			continue
		}
		if !verified(r.ObjectMeta) {
			return nil, errors.New("unverified API role")
		}
		result[r.Name] = apiGrant{role: r}
	}
	for i := range bindings.Items {
		b := &bindings.Items[i]
		if !managed(b.Name) && !(b.RoleRef.Kind == "Role" && managed(b.RoleRef.Name)) {
			continue
		}
		expected := grantFor(instance, b.Name, b.Labels[coreapi.ApplicationUIDLabel], b.Labels[coreapi.PublisherLabel]).binding
		if !managed(b.Name) || !verified(b.ObjectMeta) || b.RoleRef != expected.RoleRef || !slices.Equal(b.Subjects, expected.Subjects) {
			return nil, errors.New("unverified API binding")
		}
		grant := result[b.Name]
		grant.binding = b
		result[b.Name] = grant
	}
	return result, nil
}

// Removing an Application and its declarations in one commit must leave
// Flux able to prune them, even if the same commit introduces new kinds.
func retainUntilPruned(ctx context.Context, live client.Reader, instance string, old apiGrant, want map[string]apiGrant, complete bool, approvals map[string]string) error {
	if old.role == nil || old.binding == nil {
		return nil
	}
	next, ok := want[flux.ExtensionReconciler]
	if !ok {
		next = grantFor(instance, flux.ExtensionReconciler, "", "")
	}
	var obsolete []rbac.PolicyRule
	for _, r := range old.role.Rules {
		if len(r.APIGroups) != 1 || len(r.Resources) != 1 || !catalog.ExternalGroup(r.APIGroups[0]) || len(validation.IsDNS1035Label(r.Resources[0])) != 0 || !reflect.DeepEqual(r, syncRule(r.APIGroups[0], r.Resources[0])) {
			return errors.New("unverified Flux grant")
		}
		// Revocation ends the right to prune too. Withdraw declarations
		// before removing their Registry delegation.
		if group := r.APIGroups[0]; catalog.DelegatableGroup(group) && approvals[coreapi.GroupApprovalPrefix+group] == "" {
			continue
		}
		if !slices.ContainsFunc(next.role.Rules, func(rule rbac.PolicyRule) bool { return reflect.DeepEqual(r, rule) }) {
			obsolete = append(obsolete, r)
		}
	}
	if len(obsolete) == 0 {
		return nil
	}
	if complete {
		pruned, err := syncsCurrent(ctx, live, instance)
		if err != nil || pruned {
			return err
		}
	}
	next.role.Rules = append(next.role.Rules, obsolete...)
	want[flux.ExtensionReconciler] = next
	return nil
}

func syncsCurrent(ctx context.Context, live client.Reader, instance string) (bool, error) {
	revision := ""
	for _, ref := range [][2]string{{"GitRepository", flux.Binding}, {"Kustomization", flux.Binding}, {"Kustomization", flux.ExtensionBinding}} {
		kind, name := ref[0], ref[1]
		obj := controller.Resource(kind)
		if kind == "GitRepository" {
			obj.SetAPIVersion("source.toolkit.fluxcd.io/v1")
		}
		if err := live.Get(ctx, client.ObjectKey{Namespace: coreapi.DefaultSync, Name: name}, obj); err != nil {
			return false, err
		}
		if !controller.BootstrapOwned(obj) || obj.GetLabels()[flux.InstanceLabel] != instance {
			return false, errors.New("unverified Flux inventory")
		}
		spec, _ := obj.Object["spec"].(map[string]any)
		if kind == "GitRepository" {
			revision, _, _ = unstructured.NestedString(obj.Object, "status", "artifact", "revision")
		}
		if revision == "" || source.Health(obj.Object) != source.Ready || !source.ReconciliationEnabled(spec) || kind == "Kustomization" && !source.RevisionMatches(obj.Object, kind, revision) {
			return false, nil
		}
	}
	return true, nil
}

func reconcileGrants(ctx context.Context, live client.Reader, api client.Writer, instance string, apps map[string]coreapi.Application, uids map[string]string, reads map[string]readRequest, selected *catalog.Catalog, complete bool) error {
	approved, err := registryApprovals(ctx, live)
	if err != nil {
		return err
	}
	if approved.Labels[flux.InstanceLabel] != instance {
		return errors.New("Registry approvals changed instance")
	}
	want, err := desiredGrants(instance, apps, uids, approved.Data, selected)
	if err != nil {
		return err
	}
	current, err := observedGrants(ctx, live, instance)
	if err != nil {
		return err
	}
	if err := retainUntilPruned(ctx, live, instance, current[flux.ExtensionReconciler], want, complete, approved.Data); err != nil {
		return err
	}
	for name, request := range reads {
		id := coreapi.ReadPrefix + name
		rules, err := coreapi.RuntimeReads(request.raw, selected)
		if request.pending || errors.Is(err, coreapi.ErrRuntimeTarget) && !complete {
			// Do not infer withdrawal from an incomplete inventory.
			old := current[id]
			if old.role != nil && old.role.Labels[coreapi.ApplicationUIDLabel] == uids[name] && old.role.Labels[coreapi.RegistryLabel] == apps[name].Package.Registry {
				original, _ := json.Marshal(old.role.Rules)
				if coreapi.ApprovedReads(approved.Data, apps[name].Package.Registry, string(original)) {
					delete(current, id)
				}
			}
			continue
		}
		if err != nil || len(rules) == 0 {
			continue
		}
		registry := apps[name].Package.Registry
		if !coreapi.ApprovedReads(approved.Data, registry, request.raw) {
			return errors.New("Registry read approval changed")
		}
		role, binding := coreapi.ReadGrant(instance, name, uids[name], registry, rules)
		want[id] = apiGrant{role: role, binding: binding}
	}
	pending := maps.Clone(want)
	for id, got := range current {
		next := want[id]
		switch {
		case next.role == nil:
			// A pending definition cannot prove withdrawal. A missing provider,
			// revoked trust or replaced identity is independently authoritative.
			if app, ok := strings.CutPrefix(id, apiPrefix); ok && !complete && apps[app].Namespace == coreapi.IsolatedNamespace {
				if got.role != nil && slices.ContainsFunc(got.role.Rules, func(r rbac.PolicyRule) bool {
					id := got.role.Labels[coreapi.PublisherLabel]
					return len(r.APIGroups) == 1 && catalog.DelegatableGroup(r.APIGroups[0]) &&
						(approved.Data[coreapi.GroupApprovalPrefix+r.APIGroups[0]] != id || !approvedPublisher(approved.Data, apps[app].Package, id))
				}) {
					pending[id] = apiGrant{}
					continue
				}
				uid := uids[app]
				if uid != "" && (got.role == nil || got.role.Labels[coreapi.ApplicationUIDLabel] == uid) && (got.binding == nil || got.binding.Labels[coreapi.ApplicationUIDLabel] == uid) {
					continue
				}
			}
			pending[id] = apiGrant{}
		case got.role != nil && got.binding != nil && maps.Equal(got.role.Labels, next.role.Labels) && maps.Equal(got.binding.Labels, next.binding.Labels) && reflect.DeepEqual(got.role.Rules, next.role.Rules):
			delete(pending, id)
		}
	}
	if len(pending) == 0 {
		return nil
	}
	latestReads := map[string]readRequest{}
	verified, ids, err := trustedApplications(ctx, live, instance, latestReads)
	if err != nil {
		return err
	}
	if !maps.Equal(reads, latestReads) || !maps.Equal(ids, uids) || !maps.EqualFunc(verified, apps, source.SameApplication) {
		return errors.New("API providers changed")
	}
	latest, err := registryApprovals(ctx, live)
	if err != nil {
		return err
	}
	if latest.UID != approved.UID || latest.ResourceVersion != approved.ResourceVersion {
		return errors.New("Registry approvals changed")
	}
	for _, id := range slices.Sorted(maps.Keys(pending)) {
		if err := applyGrant(ctx, api, current[id], pending[id]); err != nil {
			return err
		}
	}
	return nil
}

func applyGrant(ctx context.Context, api client.Writer, got, next apiGrant) error {
	// Never activate a stale binding under a new role or give a replacement
	// Application its predecessor's grant. Observe each removal before reuse.
	if b := got.binding; b != nil && (next.binding == nil || got.role == nil || !maps.Equal(b.Labels, next.binding.Labels) || !maps.Equal(got.role.Labels, next.role.Labels)) {
		return api.Delete(ctx, b, client.Preconditions{UID: &b.UID, ResourceVersion: &b.ResourceVersion})
	}
	r := got.role
	if r != nil && (next.role == nil || !maps.Equal(r.Labels, next.role.Labels)) {
		return api.Delete(ctx, r, client.Preconditions{UID: &r.UID, ResourceVersion: &r.ResourceVersion})
	}
	if r == nil {
		r = next.role.DeepCopy()
		if err := api.Create(ctx, r); err != nil {
			return err
		}
		if strings.HasPrefix(r.Name, coreapi.ReadPrefix) {
			return nil
		}
	} else if !reflect.DeepEqual(r.Rules, next.role.Rules) {
		r.Rules = next.role.Rules
		if err := api.Update(ctx, r); err != nil {
			return err
		}
	}
	if got.binding == nil {
		if !reflect.DeepEqual(r.Rules, next.role.Rules) || !maps.Equal(r.Labels, next.role.Labels) {
			return errors.New("API role changed before binding")
		}
		return api.Create(ctx, next.binding)
	}
	return nil
}
