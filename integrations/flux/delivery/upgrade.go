package delivery

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/distribution"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	fluxsource "github.com/theking90000/chomage/integrations/flux/source"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const rbac = "rbac.authorization.k8s.io/v1"

var (
	errRole          = errors.New("cannot establish an exclusively owned base binding for Helm access")
	errSourcePending = errors.New("waiting for the approved source before granting Application access")
)

func (k client) desired() []kubernetes.Object {
	objects := flux.BindingResources(k.config, k.credentials.identity, k.credentials.knownHosts)
	var secrets []kubernetes.Object
	encode := base64.StdEncoding.EncodeToString
	add := func(space, name string, data kubernetes.Fields) {
		secrets = append(secrets, kubernetes.Resource("v1", "Secret", space, name, kubernetes.Fields{"type": "Opaque", "immutable": true, "data": data}))
	}
	if distribution.Includes("editor") && len(k.clusterWriter) > 0 && k.config.PlatformRef() != "" {
		for _, credential := range []struct {
			name string
			key  []byte
		}{{flux.KeySecret, k.credentials.identity}, {flux.WriterSecret, k.clusterWriter}} {
			add(flux.Editor, credential.name, kubernetes.Fields{"identity": encode(credential.key), "known_hosts": encode(k.credentials.knownHosts), "repository": encode([]byte(k.config.GitOps.Repository))})
		}
	}
	if len(k.operatorIdentity) > 0 {
		add(coreapi.DefaultSync, "chomage-operator-age", kubernetes.Fields{"identity": encode(k.operatorIdentity)})
	}
	if auth := k.registryAuth[k.config.PullRegistry().Credential]; len(auth) > 0 && k.config.PlatformRef() != "" {
		for _, ns := range append(flux.PlatformNamespaces(), coreapi.PlatformNamespace) {
			secrets = append(secrets, flux.PullSecret(ns, auth))
		}
	}
	for _, name := range k.config.ChartRegistries() {
		if ref := k.config.Registries[name].Credential; ref != "" {
			secrets = append(secrets, flux.ChartCredential(coreapi.DefaultWorkloads, name, ref, k.registryAuth[ref]))
		}
	}
	secrets = flux.Owned(k.config, secrets)
	// Seed credentials only after the namespaces and the reader are verified.
	index := slices.IndexFunc(objects, func(o kubernetes.Object) bool { return o.Kind == "GitRepository" })
	return slices.Insert(objects, index, secrets...)
}

func key(o kubernetes.Object) string {
	return o.Kind + "/" + o.Metadata.Namespace + "/" + o.Metadata.Name
}

// Compare against the actual core renderer. Pin the sole allowed rule
// separately so a future renderer change cannot broaden this transition.
func review(c instance.Config, o kubernetes.Object, live kubernetes.Fields) (*action, error) {
	a, err := compareObject(c, o, live)
	if err == nil || len(c.Applications) == 0 || o.Kind != "Role" || o.Metadata.Name != flux.Reconciler ||
		o.APIVersion != rbac || o.Metadata.Namespace != coreapi.DefaultWorkloads {
		return a, err
	}
	base := c
	base.Applications = nil
	base.Permissions = nil
	for _, original := range flux.BindingResources(base, nil, nil) {
		if key(original) != key(o) {
			continue
		}
		if changed, e := inspect(original, live); e != nil || changed != nil {
			return nil, errRole
		}
		extra := kubernetes.Fields{"apiGroups": []any{coreapi.Group}, "resources": []any{"applications"}, "verbs": []any{"get", "list", "watch", "create", "patch", "update", "delete"}}
		want, e := declared(o)
		if e != nil {
			return nil, e
		}
		rules, ok := live["rules"].([]any)
		if !ok || len(rules) == 0 || !reflect.DeepEqual(want["rules"], append(slices.Clone(rules), extra)) {
			return nil, errRole
		}
		change := conditional(o, live)
		change.upgrade = true
		change.patch = append(change.patch,
			kubernetes.Fields{"op": "test", "path": "/rules", "value": rules},
			kubernetes.Fields{"op": "add", "path": "/rules/-", "value": extra})
		return change, nil
	}
	return nil, errRole
}

type inventoryPlan struct {
	changes []action
	uids    map[string]string
}

// compareAll uses only the supplied snapshot. A nil entry is a confirmed absence.
func compareAll(c instance.Config, objects []kubernetes.Object, observed []kubernetes.Fields) (inventoryPlan, error) {
	if c.GitOps == nil || len(objects) != len(observed) {
		return inventoryPlan{}, errors.New("incomplete GitOps inventory")
	}
	uids := make(map[string]string, len(objects))
	var changes []action
	var upgrade *action
	for i, o := range objects {
		live := observed[i]
		a, err := review(c, o, live)
		if err != nil {
			return inventoryPlan{}, err
		}
		if live != nil {
			uids[key(o)] = field(live, "metadata", "uid")
		}
		if a == nil {
			continue
		}
		if a.upgrade {
			upgrade = a
			continue
		}
		changes = append(changes, *a)
	}
	// Never recreate a principal or Role under a standing grant. A missing
	// core Role must not turn a permission expansion into an ordinary create.
	const apps = coreapi.DefaultWorkloads
	const platformSync = "Kustomization/" + coreapi.PlatformNamespace + "/" + coreapi.PlatformSource
	// Use the rendered binding itself to find its principal, including cross-namespace grants.
	for _, o := range objects {
		if o.Kind != "RoleBinding" && o.Kind != "ClusterRoleBinding" {
			continue
		}
		name := o.Metadata.Name
		ref := child(o.Fields, "roleRef")
		role := uids[field(ref, "kind")+"/"+o.Metadata.Namespace+"/"+field(ref, "name")] != ""
		bound := uids[key(o)] != ""
		consumer := platformSync
		switch name {
		case flux.Reconciler:
			consumer = "Kustomization/" + coreapi.DefaultSync + "/" + flux.Binding
		case flux.SelfUpdate, flux.ImageReflector:
			// Delegation and the updater's dedicated reflector grant can
			// be reconciled after the first platform release.
			consumer = ""
		default:
			if o.Kind == "ClusterRoleBinding" && coreapi.ValidPublisher(name) {
				consumer = ""
				if bound && (uids["ValidatingAdmissionPolicy//"+flux.PublisherPolicy] == "" || uids["ValidatingAdmissionPolicyBinding//"+flux.PublisherPolicy] == "") {
					return inventoryPlan{}, fmt.Errorf("%w, incomplete publisher admission boundary", errRole)
				}
			}
		}
		if bound && !role || !bound && uids[consumer] != "" {
			return inventoryPlan{}, fmt.Errorf("%w, incomplete permissions for %s", errRole, name)
		}
		subjects, _ := o.Fields["subjects"].([]kubernetes.Fields)
		// A ClusterRole may exist before its binding during bootstrap.
		checkAccount := bound || o.Kind == "RoleBinding" && role
		for _, subject := range subjects {
			if subject["kind"] == "ServiceAccount" && checkAccount && uids["ServiceAccount/"+field(subject, "namespace")+"/"+field(subject, "name")] == "" {
				return inventoryPlan{}, fmt.Errorf("%w, missing account for %s", errRole, name)
			}
		}
	}
	if uids["ClusterRoleBinding//"+flux.AccessController] != "" || uids["ClusterRoleBinding//"+coreapi.DefinitionInstaller] != "" ||
		uids["RoleBinding/"+apps+"/"+flux.AccessController] != "" || uids["RoleBinding/"+apps+"/"+flux.Operator] != "" {
		for _, o := range objects {
			if (o.Kind == "ValidatingAdmissionPolicy" || o.Kind == "ValidatingAdmissionPolicyBinding") &&
				(strings.HasPrefix(o.Metadata.Name, flux.AccessController+"-") || strings.HasPrefix(o.Metadata.Name, coreapi.DefinitionInstaller)) && uids[key(o)] == "" {
				return inventoryPlan{}, fmt.Errorf("%w, missing admission for %s", errRole, o.Metadata.Name)
			}
		}
	}
	if uids["RoleBinding/"+apps+"/"+flux.Operator] != "" && (uids["ValidatingAdmissionPolicy//"+flux.Operator] == "" || uids["ValidatingAdmissionPolicyBinding//"+flux.Operator] == "") {
		return inventoryPlan{}, fmt.Errorf("%w, incomplete operator admission boundary", errRole)
	}
	if uids["ClusterRoleBinding//"+flux.CRDInstaller] == "" {
		if uids[platformSync] != "" || uids["Kustomization/"+coreapi.PlatformNamespace+"/"+coreapi.CRDSource] != "" {
			return inventoryPlan{}, fmt.Errorf("%w, missing CRD installer binding", errRole)
		}
	} else {
		if distribution.Includes("editor") && (uids["ValidatingAdmissionPolicy//"+flux.PermissionRules] == "" || uids["ValidatingAdmissionPolicyBinding//"+flux.PermissionRules] == "") {
			return inventoryPlan{}, fmt.Errorf("%w, incomplete Permission admission boundary", errRole)
		}
		for _, dependency := range []string{"ClusterRole//", "ValidatingAdmissionPolicy//", "ValidatingAdmissionPolicyBinding//", "ServiceAccount/" + coreapi.PlatformNamespace + "/"} {
			if uids[dependency+flux.CRDInstaller] == "" {
				return inventoryPlan{}, fmt.Errorf("%w, incomplete CRD installer boundary", errRole)
			}
		}
	}
	if upgrade != nil {
		if len(changes) != 0 {
			return inventoryPlan{}, errRole
		}
		changes = append(changes, *upgrade)
	}
	return inventoryPlan{changes: changes, uids: uids}, nil
}

// Check live permissions even when nothing needs repair. Only a verified
// inventory supplies the identities for subsequent writes and verification.
func (k *client) planInventory(ctx context.Context, objects []kubernetes.Object, observed []kubernetes.Fields) ([]action, error) {
	plan, err := compareAll(k.config, objects, observed)
	if err != nil {
		return nil, err
	}
	candidate := *k
	candidate.uids = plan.uids
	for _, a := range plan.changes {
		if err := candidate.unusedGroups(ctx, a); err != nil {
			return nil, err
		}
	}
	if err := candidate.guardBindings(ctx, plan.changes); err != nil {
		return nil, err
	}
	k.uids = plan.uids
	return plan.changes, nil
}

// Namespaced Roles can be granted by any RoleBinding in the same namespace.
// Check the complete collection, including names outside our renderer, so a
// dormant foreign binding cannot inherit newly granted permissions.
func (k client) guardBindings(ctx context.Context, changes []action) error {
	const apps = coreapi.DefaultWorkloads
	if k.uids["Namespace//"+flux.Editor] != "" && slices.ContainsFunc(changes, func(a action) bool {
		return a.object.Metadata.Namespace == flux.Editor && (a.object.Kind == "ServiceAccount" || a.provisionsEditorGit())
	}) {
		if err := k.checkWorkloads(ctx, flux.Editor); err != nil {
			return err
		}
	}
	if k.uids["Namespace//"+apps] == "" {
		return nil
	}
	if len(k.config.Applications) == 0 {
		repo := kubernetes.Resource("source.toolkit.fluxcd.io/v1", "HelmRepository", apps, flux.Binding, nil)
		if live, err := k.get(ctx, repo); err != nil || live != nil {
			return errors.New("cannot establish core-only scope, review release resources")
		}
	}
	// A dormant ClusterRoleBinding could silently grant a different
	// principal access when an installer role is created or extended.
	publishers := map[string]bool{}
	for _, a := range changes {
		if id := a.object.Metadata.Name; a.create && coreapi.ValidPublisher(id) {
			publishers[id] = true
		}
	}
	if len(publishers) != 0 || slices.ContainsFunc(changes, func(a action) bool { return a.object.Kind == "ClusterRole" }) {
		bindings, err := k.list(ctx, rbac, "ClusterRoleBinding", "/apis/"+rbac+"/clusterrolebindings")
		if err != nil {
			return err
		}
		// RoleBindings in other namespaces may reference the new
		// installer ClusterRole even before it exists.
		local, err := k.list(ctx, rbac, "RoleBinding", "/apis/"+rbac+"/rolebindings")
		if err != nil {
			return err
		}
		for _, b := range append(bindings, local...) {
			if publishers[field(b, "metadata", "name")] || !publisherSubjects(b) {
				return errRole
			}
			if field(b, "roleRef", "kind") != "ClusterRole" {
				continue
			}
			if slices.ContainsFunc(changes, func(a action) bool {
				name := field(b, "roleRef", "name")
				if a.object.Kind != "ClusterRole" || a.object.Metadata.Name != name {
					return false
				}
				// Only the original binding may inherit an extended grant.
				return a.create || field(b, "metadata", "namespace") != "" || field(b, "metadata", "name") != name ||
					field(b, "metadata", "uid") == "" || k.uids["ClusterRoleBinding//"+name] != field(b, "metadata", "uid")
			}) {
				return errRole
			}
		}
	}
	objects := k.desired()
	if k.uids["Namespace//"+coreapi.DefaultSync] != "" && k.config.PlatformRef() != "" {
		// Never activate an alternate binding by creating the sync reader.
		bindings, err := k.list(ctx, rbac, "RoleBinding", "/apis/"+rbac+"/namespaces/"+coreapi.DefaultSync+"/rolebindings")
		if err != nil {
			return err
		}
		syncRoles := map[string]bool{}
		for _, o := range objects {
			if o.Kind == "Role" && o.Metadata.Namespace == coreapi.DefaultSync {
				syncRoles[o.Metadata.Name] = true
			}
		}
		for _, b := range bindings {
			role := field(b, "roleRef", "name")
			// A smaller distribution cannot silently adopt a previous build's grants.
			editorGrant := distribution.Includes("editor") && strings.HasPrefix(role, fluxsource.PermissionPrefix)
			managed := field(b, "metadata", "labels", flux.OwnerLabel) == flux.Owner && !editorGrant
			uid := field(b, "metadata", "uid")
			if (syncRoles[role] || managed) && (field(b, "metadata", "name") != role || uid == "" || uid != k.uids["RoleBinding/"+coreapi.DefaultSync+"/"+role]) {
				return errRole
			}
		}
	}
	// A waiting HelmRelease or binding must not inherit the installer identity.
	spaces := flux.PlatformNamespaces()
	if k.config.PlatformRef() != "" {
		spaces = append(spaces, coreapi.PlatformNamespace)
	}
	err := kubernetes.Parallel(ctx, len(spaces), func(i int) error {
		space := spaces[i]
		if k.uids["Namespace//"+space] == "" {
			return nil
		}
		releases, err := k.list(ctx, "helm.toolkit.fluxcd.io/v2", "HelmRelease", "/apis/helm.toolkit.fluxcd.io/v2/namespaces/"+space+"/helmreleases")
		if err != nil {
			return err
		}
		for _, hr := range releases {
			if k.uids["Kustomization/"+coreapi.PlatformNamespace+"/"+coreapi.PlatformSource] == "" ||
				field(hr, "metadata", "namespace") != space ||
				!slices.ContainsFunc(flux.PlatformComponents(), func(c flux.PlatformComponent) bool {
					return c.Namespace == space && c.Name == field(hr, "metadata", "name") && c.Installer == field(hr, "spec", "serviceAccountName")
				}) ||
				!fluxsource.SyncedBy(hr, coreapi.PlatformSource, coreapi.PlatformNamespace) {
				return fmt.Errorf("unverified HelmRelease in %s", space)
			}
		}
		for _, kind := range []string{"Role", "RoleBinding", "Kustomization"} {
			// The sync namespace also hosts dynamic Permission grants, checked separately.
			if space == coreapi.DefaultSync && kind != "Kustomization" {
				continue
			}
			approved := map[string]string{}
			api := rbac
			if kind == "Kustomization" {
				api = "kustomize.toolkit.fluxcd.io/v1"
			}
			for _, o := range objects {
				if o.Kind == kind && o.Metadata.Namespace == space {
					if uid := k.uids[key(o)]; uid != "" {
						approved[o.Metadata.Name] = uid
					}
				}
			}
			if err := k.checkInventory(ctx, space, api, kind, approved); err != nil {
				return fmt.Errorf("cannot verify dedicated %s inventory in %s", kind, space)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	bindings, err := k.list(ctx, rbac, "RoleBinding", "/apis/"+rbac+"/namespaces/"+apps+"/rolebindings")
	if err != nil {
		return err
	}
	var accounts [][2]string
	var declarationRoles []string
	for _, o := range objects {
		if o.Kind == "ServiceAccount" {
			accounts = append(accounts, [2]string{o.Metadata.Namespace, o.Metadata.Name})
		}
		if o.Kind == "Role" && o.Metadata.Namespace == apps {
			declarationRoles = append(declarationRoles, o.Metadata.Name)
		}
	}
	seen := map[string]bool{}
	for _, o := range bindings {
		m := child(o, "metadata")
		name := field(m, "name")
		roleKind := field(o, "roleRef", "kind")
		if m["namespace"] != apps || name == "" || seen[name] || field(o, "roleRef", "name") == "" ||
			(roleKind != "Role" && roleKind != "ClusterRole") || field(o, "roleRef", "apiGroup") != "rbac.authorization.k8s.io" {
			return errRole
		}
		seen[name] = true
		if name == flux.ExtensionReconciler || slices.Contains(declarationRoles, name) {
			if o["apiVersion"] != nil && o["apiVersion"] != rbac || o["kind"] != nil && o["kind"] != "RoleBinding" {
				return errRole
			}
			o["kind"], o["apiVersion"] = "RoleBinding", rbac
		}
		if name == flux.ExtensionReconciler {
			// This binding is maintained in the cluster. Verify the only
			// permitted subject and role without taking ownership of it.
			subjects, _ := o["subjects"].([]any)
			if roleKind != "Role" || field(o, "roleRef", "name") != name ||
				field(m, "labels", flux.OwnerLabel) != coreapi.WorkloadOwner || field(m, "labels", flux.InstanceLabel) != k.config.Cluster.Trust.SystemUID ||
				!reflect.DeepEqual(subjects, []any{kubernetes.Fields{"kind": "ServiceAccount", "namespace": coreapi.DefaultSync, "name": flux.ExtensionReconciler}}) {
				return errRole
			}
			continue
		}
		if slices.Contains(declarationRoles, name) {
			if k.uids["RoleBinding/"+apps+"/"+name] != field(m, "uid") || !coreapi.UUID(field(m, "uid")) {
				return errRole
			}
			for _, want := range objects {
				if want.Kind == "RoleBinding" && want.Metadata.Namespace == apps && want.Metadata.Name == name {
					if change, err := inspect(want, o); err != nil || change != nil {
						return errRole
					}
				}
			}
			continue
		}
		role := field(o, "roleRef", "name")
		if field(o, "roleRef", "kind") == "Role" && slices.Contains(declarationRoles, role) {
			return errRole
		}
		subjects, ok := o["subjects"].([]any)
		if !ok && o["subjects"] != nil {
			return errRole
		}
		for _, sub := range subjects {
			s, ok := sub.(map[string]any)
			if !ok || field(s, "name") == "" || field(s, "kind") == "" {
				return errRole
			}
			accountNS := field(s, "namespace")
			if accountNS == "" {
				accountNS = apps
			}
			user, isSA := strings.CutPrefix(field(s, "name"), "system:serviceaccount:"+apps+":")
			if s["kind"] == "ServiceAccount" && accountNS == apps && workloadInstaller(field(s, "name")) ||
				s["kind"] == "User" && isSA && workloadInstaller(user) ||
				s["kind"] == "Group" && s["name"] == "system:serviceaccounts:"+apps {
				return errRole
			}
			for _, pair := range accounts {
				ns, account := pair[0], pair[1]
				if s["kind"] == "ServiceAccount" && accountNS == ns && s["name"] == account ||
					s["kind"] == "User" && s["name"] == "system:serviceaccount:"+ns+":"+account ||
					s["kind"] == "Group" && (s["name"] == "system:authenticated" || s["name"] == "system:serviceaccounts" || s["name"] == "system:serviceaccounts:"+ns) {
					return errRole
				}
			}
		}
	}
	for _, name := range declarationRoles {
		if seen[name] != (k.uids["RoleBinding/"+apps+"/"+name] != "") {
			return errRole
		}
	}
	if slices.ContainsFunc(changes, func(a action) bool {
		return a.object.Metadata.Name == flux.CRDInstaller && k.uids["Namespace//"+coreapi.PlatformNamespace] != ""
	}) {
		pods, err := k.list(ctx, "v1", "Pod", "/api/v1/namespaces/"+coreapi.PlatformNamespace+"/pods?fieldSelector=spec.serviceAccountName%3D"+flux.CRDInstaller+"&limit=1")
		if err != nil || len(pods) != 0 {
			return errors.New("cannot grant the CRD installer identity to an existing or unverifiable pod")
		}
	}
	// A running platform may already have HelmReleases when the updater
	// gains its own reflector. Only the new principal must be unused.
	active := k.uids["Kustomization/"+coreapi.PlatformNamespace+"/"+coreapi.PlatformSource] != ""
	if active {
		for id := range publishers {
			pods, err := k.list(ctx, "v1", "Pod", "/api/v1/namespaces/"+apps+"/pods?fieldSelector=spec.serviceAccountName%3D"+id+"&limit=1")
			if err != nil || len(pods) != 0 {
				return errors.New("cannot activate a publisher identity with unverified pod use")
			}
		}
	}
	if active && slices.ContainsFunc(changes, func(a action) bool {
		return a.create && a.object.Metadata.Name == flux.ImageReflector
	}) {
		pods, err := k.list(ctx, "v1", "Pod", "/api/v1/namespaces/"+flux.Updater+"/pods?fieldSelector=spec.serviceAccountName%3D"+flux.ImageReflector+"&limit=1")
		if err != nil || len(pods) != 0 {
			return errors.New("cannot grant the image reflector identity to an existing or unverifiable pod")
		}
	}
	if slices.ContainsFunc(changes, func(a action) bool {
		if a.object.Metadata.Name == flux.CRDInstaller || a.object.Metadata.Name == flux.SelfUpdate || active && (a.object.Metadata.Name == flux.ImageReflector || publishers[a.object.Metadata.Name]) {
			return false
		}
		return a.upgrade || a.create && (a.object.Kind == "Role" || a.object.Kind == "RoleBinding" || a.object.Kind == "ServiceAccount" || a.object.Kind == "ClusterRoleBinding" || a.object.Kind == "ClusterRole")
	}) {
		// Never activate a dedicated impersonation account already used by
		// a workload. A pod can request a token even when automount is off.
		principals := [][2]string{{coreapi.DefaultSync, flux.Reconciler}}
		if k.config.PlatformRef() != "" && !active {
			for _, pair := range accounts {
				// The editor has a stronger precondition covering all workload types.
				if pair[0] != flux.Editor && pair[1] != flux.Reconciler && pair[1] != flux.CRDInstaller {
					principals = append(principals, pair)
				}
			}
		}
		for _, pair := range principals {
			ns, sa := pair[0], pair[1]
			pods, err := k.list(ctx, "v1", "Pod", "/api/v1/namespaces/"+ns+"/pods?fieldSelector=spec.serviceAccountName%3D"+sa+"&limit=1")
			if err != nil || len(pods) != 0 {
				return errors.New("cannot grant privileges to a service account with unverified pod use")
			}
		}
		if len(k.config.Applications) == 0 {
			return nil
		}
		pending, err := k.list(ctx, "helm.toolkit.fluxcd.io/v2", "HelmRelease", "/apis/helm.toolkit.fluxcd.io/v2/namespaces/"+apps+"/helmreleases?limit=1")
		if err != nil || len(pending) != 0 {
			return errors.New("pre-existing or unverifiable HelmReleases, review before enabling delivery")
		}
	}
	return nil
}

// Refuse unreviewed grants or releases in a dedicated namespace.
func (k client) checkInventory(ctx context.Context, space, api, kind string, approved map[string]string) error {
	items, err := k.list(ctx, api, kind, "/apis/"+api+"/namespaces/"+space+"/"+strings.ToLower(kind)+"s")
	if err != nil {
		return err
	}
	found := map[string]string{}
	for _, item := range items {
		id := field(item, "metadata", "name")
		uid := field(item, "metadata", "uid")
		if id == "" || uid == "" || found[id] != "" || field(item, "metadata", "namespace") != space || child(item, "metadata")["deletionTimestamp"] != nil {
			return errRole
		}
		found[id] = uid
	}
	if !maps.Equal(found, approved) {
		return errRole
	}
	return nil
}

func (k client) list(ctx context.Context, api, kind, path string) ([]kubernetes.Fields, error) {
	b, err := k.call(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	defer clear(b)
	var list struct {
		APIVersion, Kind string
		Metadata         *struct {
			Continue           string
			RemainingItemCount int
		}
		Items []kubernetes.Fields
	}
	if json.Unmarshal(b, &list) != nil || list.Kind != kind+"List" || list.APIVersion != api ||
		list.Metadata == nil || list.Metadata.Continue != "" || list.Metadata.RemainingItemCount != 0 || list.Items == nil {
		return nil, fmt.Errorf("cannot verify complete %s inventory", kind)
	}
	return list.Items, nil
}

func (a action) provisionsEditorGit() bool {
	o := a.object
	return o.Kind == "Secret" && o.Metadata.Namespace == flux.Editor && (o.Metadata.Name == flux.KeySecret || o.Metadata.Name == flux.WriterSecret)
}

// A pending pod or controller could mount the writer as soon as it exists.
// Never restore credentials underneath an existing workload.
func (k client) checkWorkloads(ctx context.Context, space string) error {
	checks := []struct{ api, kind string }{
		{"v1", "Pod"}, {"v1", "ReplicationController"},
		{"apps/v1", "Deployment"}, {"apps/v1", "ReplicaSet"}, {"apps/v1", "StatefulSet"}, {"apps/v1", "DaemonSet"},
		{"batch/v1", "Job"}, {"batch/v1", "CronJob"},
	}
	return kubernetes.Parallel(ctx, len(checks), func(i int) error {
		check := checks[i]
		prefix := "/apis/" + check.api
		if check.api == "v1" {
			prefix = "/api/v1"
		}
		path := prefix + "/namespaces/" + space + "/" + strings.ToLower(check.kind) + "s?limit=1"
		items, err := k.list(ctx, check.api, check.kind, path)
		if err != nil || len(items) > 0 {
			return fmt.Errorf("cannot provision credentials in %s, review existing or unverifiable %s workloads", space, check.kind)
		}
		return nil
	})
}
