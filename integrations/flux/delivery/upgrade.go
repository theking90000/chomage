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

	"github.com/theking90000/chomage/configuration/intent"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const rbac = "rbac.authorization.k8s.io/v1"

var (
	errRole          = errors.New("cannot establish an exclusively owned base binding for Helm access")
	errSourcePending = errors.New("waiting for the approved source before granting Application access")
)

func (k client) desired() []kubernetes.Object {
	objects := flux.BindingResources(k.config, k.credentials.identity, k.credentials.knownHosts)
	g := k.config.GitOps
	var secrets []kubernetes.Object
	encode := base64.StdEncoding.EncodeToString
	add := func(space, name string, data kubernetes.Fields) {
		secrets = append(secrets, kubernetes.Resource("v1", "Secret", space, name, kubernetes.Fields{"type": "Opaque", "immutable": true, "data": data}))
	}
	if len(k.clusterWriter) > 0 && k.config.PlatformRef() != "" {
		for _, credential := range []struct {
			name string
			key  []byte
		}{{flux.KeySecret, k.credentials.identity}, {flux.WriterSecret, k.clusterWriter}} {
			add(flux.Editor, credential.name, kubernetes.Fields{"identity": encode(credential.key), "known_hosts": encode(k.credentials.knownHosts), "repository": encode([]byte(g.Repository))})
		}
	}
	if len(k.operatorIdentity) > 0 {
		add(g.SyncNamespace, "chomage-operator-age", kubernetes.Fields{"identity": encode(k.operatorIdentity)})
	}
	if auth := k.registryAuth[k.config.PullRegistry().Credential]; len(auth) > 0 && k.config.PlatformRef() != "" {
		for _, component := range flux.PlatformComponents() {
			secrets = append(secrets, flux.PullSecret(component.Namespace, auth))
		}
	}
	for _, name := range k.config.ChartRegistries() {
		if ref := k.config.Registries[name].Credential; ref != "" {
			secrets = append(secrets, flux.ChartCredential(g.WorkloadNamespace, name, ref, k.registryAuth[ref]))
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
func review(c intent.Config, o kubernetes.Object, live kubernetes.Fields) (*action, error) {
	a, err := compareObject(c, o, live)
	if err == nil || c.Charts == "" || o.Kind != "Role" || o.Metadata.Name != flux.Reconciler ||
		o.APIVersion != rbac || o.Metadata.Namespace != c.GitOps.WorkloadNamespace {
		return a, err
	}
	base := c
	base.Charts = ""
	base.Applications = nil
	base.Permissions = nil
	for _, original := range flux.BindingResources(base, nil, nil) {
		if key(original) != key(o) {
			continue
		}
		if changed, e := inspect(original, live); e != nil || changed != nil {
			return nil, errRole
		}
		extra := kubernetes.Fields{"apiGroups": []any{"chomage.dev"}, "resources": []any{"applications"}, "verbs": []any{"get", "list", "watch", "create", "patch", "update", "delete"}}
		want, e := declared(o)
		if e != nil {
			return nil, e
		}
		rules, ok := live["rules"].([]any)
		if !ok || len(rules) != 1 || !reflect.DeepEqual(want["rules"], []any{rules[0], extra}) {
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

func releaseObject(o kubernetes.Object) bool {
	return o.Metadata.Name == intent.Provisioner || o.Metadata.Name == intent.ApplicationInstallerRole || o.Metadata.Name == flux.Editor || o.Metadata.Namespace == flux.Editor || o.Metadata.Name == flux.CRDInstaller || o.Metadata.Namespace == flux.CRDs || o.Kind == "Namespace" && o.Metadata.Name == flux.CRDs ||
		o.Kind == "Secret" && isRegistrySecret(o.Metadata.Name) ||
		o.Metadata.Name == flux.OperatorSync || o.Metadata.Name == flux.Operator || o.Metadata.Name == flux.NetworkController || o.Kind == "HelmRepository" ||
		o.Metadata.Namespace == intent.OperatorNamespace || o.Kind == "Namespace" && o.Metadata.Name == intent.OperatorNamespace
}

type inventoryPlan struct {
	changes []action
	uids    map[string]string
}

// compareAll uses only the supplied snapshot. A nil entry is a confirmed absence.
func compareAll(c intent.Config, objects []kubernetes.Object, observed []kubernetes.Fields) (inventoryPlan, error) {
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
	apps, syncNS := c.GitOps.WorkloadNamespace, c.GitOps.SyncNamespace
	const platformSync = "Kustomization/" + intent.OperatorNamespace + "/" + intent.PlatformSource
	for _, pair := range []struct{ account, roles, name, consumer string }{
		{syncNS, apps, flux.Reconciler, "Kustomization/" + syncNS + "/" + flux.Binding},
		// The network controller is a separate Deployment in the same release.
		// Its service account is checked against that workload below.
		{intent.OperatorNamespace, apps, flux.NetworkController, ""},
		{intent.OperatorNamespace, apps, flux.Operator, platformSync},
		{intent.OperatorNamespace, apps, intent.Provisioner, platformSync},
		{intent.OperatorNamespace, intent.OperatorNamespace, intent.PlatformSource, platformSync},
		{intent.OperatorNamespace, flux.CRDs, intent.PlatformSource, platformSync},
		{intent.OperatorNamespace, flux.Editor, intent.PlatformSource, platformSync},
		{flux.Editor, flux.Editor, flux.EditorInstaller, platformSync},
		{flux.Editor, flux.Editor, flux.Editor, platformSync},
		{flux.Editor, syncNS, flux.Editor, platformSync},
		{flux.CRDs, flux.CRDs, flux.CRDInstaller, platformSync},
		{intent.OperatorNamespace, intent.OperatorNamespace, flux.OperatorInstaller, platformSync},
	} {
		role := uids["Role/"+pair.roles+"/"+pair.name] != ""
		bound := uids["RoleBinding/"+pair.roles+"/"+pair.name] != ""
		account := uids["ServiceAccount/"+pair.account+"/"+pair.name] != ""
		if bound && !role || role && !account || !bound && pair.consumer != "" && uids[pair.consumer] != "" {
			return inventoryPlan{}, fmt.Errorf("%w, incomplete permissions for %s", errRole, pair.name)
		}
	}
	editorBound := uids["ClusterRoleBinding//"+flux.Editor] != ""
	if editorBound && (uids["ClusterRole//"+flux.Editor] == "" || uids["ServiceAccount/"+flux.Editor+"/"+flux.Editor] == "") || !editorBound && uids[platformSync] != "" {
		return inventoryPlan{}, fmt.Errorf("%w, incomplete editor authentication boundary", errRole)
	}
	if uids["RoleBinding/"+apps+"/"+flux.Operator] != "" && (uids["ValidatingAdmissionPolicy//"+flux.Operator] == "" || uids["ValidatingAdmissionPolicyBinding//"+flux.Operator] == "") {
		return inventoryPlan{}, fmt.Errorf("%w, incomplete operator admission boundary", errRole)
	}
	for name, namespace := range map[string]string{flux.CRDInstaller: flux.CRDs, intent.Provisioner: intent.OperatorNamespace} {
		if uids["ClusterRoleBinding//"+name] == "" {
			if uids[platformSync] != "" {
				return inventoryPlan{}, fmt.Errorf("%w, missing %s binding", errRole, name)
			}
			continue
		}
		for _, dependency := range []string{"ClusterRole//", "ValidatingAdmissionPolicy//", "ValidatingAdmissionPolicyBinding//", "ServiceAccount/" + namespace + "/"} {
			if uids[dependency+name] == "" {
				return inventoryPlan{}, fmt.Errorf("%w, incomplete %s boundary", errRole, name)
			}
		}
		if name == intent.Provisioner && (uids["ClusterRole//"+intent.ApplicationInstallerRole] == "" || uids["RoleBinding/"+apps+"/"+name] == "") {
			return inventoryPlan{}, fmt.Errorf("%w, incomplete provisioning boundary", errRole)
		}
	}
	if uids["RoleBinding/"+syncNS+"/"+flux.OperatorSync] != "" && uids["Role/"+syncNS+"/"+flux.OperatorSync] == "" {
		return inventoryPlan{}, errRole
	}
	if uids["RoleBinding/"+intent.OperatorNamespace+"/"+flux.SelfUpdate] != "" && uids["Role/"+intent.OperatorNamespace+"/"+flux.SelfUpdate] == "" {
		return inventoryPlan{}, errRole
	}
	if upgrade != nil {
		if slices.ContainsFunc(changes, func(a action) bool { return !a.create || !releaseObject(a.object) }) {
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
	if slices.ContainsFunc(plan.changes, action.restrictsCRDs) {
		if err := candidate.checkCRDOwners(ctx); err != nil {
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
	g := k.config.GitOps
	apps := g.WorkloadNamespace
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
	if k.config.Charts == "" {
		repo := kubernetes.Resource("source.toolkit.fluxcd.io/v1", "HelmRepository", apps, flux.Binding, nil)
		if live, err := k.get(ctx, repo); err != nil || live != nil {
			return errors.New("cannot establish core-only scope, review release resources")
		}
	}
	// A dormant ClusterRoleBinding could silently grant a different
	// principal access as soon as the new installer role is created.
	if slices.ContainsFunc(changes, func(a action) bool { return a.create && a.object.Kind == "ClusterRole" }) {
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
			if field(b, "roleRef", "kind") != "ClusterRole" {
				continue
			}
			if slices.ContainsFunc(changes, func(a action) bool {
				return a.create && a.object.Kind == "ClusterRole" && a.object.Metadata.Name == field(b, "roleRef", "name")
			}) {
				return errRole
			}
		}
	}
	if k.uids["Namespace//"+g.SyncNamespace] != "" && k.config.PlatformRef() != "" {
		// Never activate an alternate binding by creating the sync reader.
		bindings, err := k.list(ctx, rbac, "RoleBinding", "/apis/"+rbac+"/namespaces/"+g.SyncNamespace+"/rolebindings")
		if err != nil {
			return err
		}
		for _, b := range bindings {
			role := field(b, "roleRef", "name")
			if (role == flux.OperatorSync || role == flux.Editor) && (field(b, "metadata", "name") != role || field(b, "metadata", "uid") != k.uids["RoleBinding/"+g.SyncNamespace+"/"+role]) {
				return errRole
			}
		}
	}
	// A waiting HelmRelease or binding must not inherit the installer identity.
	for _, component := range flux.PlatformComponents() {
		space, name, installer := component.Namespace, component.Name, component.Installer
		if k.uids["Namespace//"+space] == "" {
			continue
		}
		objects := k.desired()
		releases, err := k.list(ctx, "helm.toolkit.fluxcd.io/v2", "HelmRelease", "/apis/helm.toolkit.fluxcd.io/v2/namespaces/"+space+"/helmreleases")
		if err != nil {
			return err
		}
		for _, hr := range releases {
			labels := child(child(hr, "metadata"), "labels")
			if k.uids["Kustomization/"+intent.OperatorNamespace+"/"+intent.PlatformSource] == "" ||
				field(hr, "metadata", "namespace") != space || field(hr, "metadata", "name") != name ||
				field(hr, "spec", "serviceAccountName") != installer ||
				labels["kustomize.toolkit.fluxcd.io/name"] != intent.PlatformSource ||
				labels["kustomize.toolkit.fluxcd.io/namespace"] != intent.OperatorNamespace {
				return fmt.Errorf("unverified HelmRelease in %s", space)
			}
		}
		for _, kind := range []string{"Role", "RoleBinding", "Kustomization"} {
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
	}
	bindings, err := k.list(ctx, rbac, "RoleBinding", "/apis/"+rbac+"/namespaces/"+apps+"/rolebindings")
	if err != nil {
		return err
	}
	accounts := [][2]string{{g.SyncNamespace, flux.Reconciler}, {intent.OperatorNamespace, flux.Operator}, {intent.OperatorNamespace, flux.NetworkController}, {intent.OperatorNamespace, intent.Provisioner}, {intent.OperatorNamespace, flux.OperatorInstaller}, {intent.OperatorNamespace, intent.PlatformSource}, {flux.CRDs, flux.CRDInstaller}, {flux.Editor, flux.Editor}, {flux.Editor, flux.EditorInstaller}}
	declarationRoles := []string{flux.Reconciler, flux.Operator, flux.NetworkController, intent.Provisioner}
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
		if slices.Contains(declarationRoles, name) {
			if k.uids["RoleBinding/"+apps+"/"+name] != field(m, "uid") || !intent.UUID(field(m, "uid")) {
				return errRole
			}
			if o["apiVersion"] != nil && o["apiVersion"] != rbac || o["kind"] != nil && o["kind"] != "RoleBinding" {
				return errRole
			}
			o["kind"], o["apiVersion"] = "RoleBinding", rbac
			for _, want := range k.desired() {
				if want.Kind == "RoleBinding" && want.Metadata.Name == name {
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
			if s["kind"] == "ServiceAccount" && accountNS == apps && strings.HasPrefix(field(s, "name"), intent.ApplicationPrefix) ||
				s["kind"] == "User" && strings.HasPrefix(field(s, "name"), "system:serviceaccount:"+apps+":"+intent.ApplicationPrefix) ||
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
		return a.create && a.object.Metadata.Name == flux.CRDInstaller && k.uids["Namespace//"+flux.CRDs] != ""
	}) {
		pods, err := k.list(ctx, "v1", "Pod", "/api/v1/namespaces/"+flux.CRDs+"/pods?fieldSelector=spec.serviceAccountName%3D"+flux.CRDInstaller+"&limit=1")
		if err != nil || len(pods) != 0 {
			return errors.New("cannot grant the CRD installer identity to an existing or unverifiable pod")
		}
	}
	if slices.ContainsFunc(changes, func(a action) bool {
		if a.object.Metadata.Name == flux.CRDInstaller {
			return false
		}
		// Adding declaration reads to the dedicated controllers leaves
		// the Git impersonation account unchanged.
		if a.object.Metadata.Name == flux.OperatorSync || !a.create && a.object.Kind == "Role" &&
			(a.object.Metadata.Name == flux.Operator || a.object.Metadata.Name == flux.NetworkController || a.object.Metadata.Name == intent.Provisioner) {
			return false
		}
		// A new trusted Registry is independent of running releases.
		if a.object.Metadata.Namespace == apps && (a.object.Kind == "HelmRepository" || a.object.Kind == "Secret" && isRegistrySecret(a.object.Metadata.Name)) {
			return false
		}
		// Restoring the isolated chart source or release grants no new permissions.
		if a.object.Kind == "Kustomization" || a.object.Kind == "OCIRepository" || a.object.Metadata.Name == flux.SelfUpdate {
			return false
		}
		return a.upgrade || a.object.Kind == "Role" || a.create && (releaseObject(a.object) || a.object.Kind == "RoleBinding" || a.object.Kind == "ServiceAccount")
	}) {
		// Never activate a dedicated impersonation account already used by
		// a workload. A pod can request a token even when automount is off.
		principals := [][2]string{{g.SyncNamespace, flux.Reconciler}}
		if k.config.PlatformRef() != "" {
			fresh := k.uids["Kustomization/"+intent.OperatorNamespace+"/"+intent.PlatformSource] == ""
			if fresh {
				principals = append(principals, [2]string{intent.OperatorNamespace, intent.Provisioner}, [2]string{intent.OperatorNamespace, flux.Operator}, [2]string{intent.OperatorNamespace, flux.OperatorInstaller}, [2]string{intent.OperatorNamespace, intent.PlatformSource})
			}
			if fresh || k.uids["RoleBinding/"+apps+"/"+flux.NetworkController] == "" {
				if !fresh {
					deployment := kubernetes.Resource("apps/v1", "Deployment", intent.OperatorNamespace, flux.Operator+"-network", nil)
					if live, err := k.get(ctx, deployment); err != nil || live != nil {
						return errors.New("cannot grant network access to an existing or unverifiable Deployment")
					}
				}
				principals = append(principals, [2]string{intent.OperatorNamespace, flux.NetworkController})
			}
		}
		for _, pair := range principals {
			ns, sa := pair[0], pair[1]
			pods, err := k.list(ctx, "v1", "Pod", "/api/v1/namespaces/"+ns+"/pods?fieldSelector=spec.serviceAccountName%3D"+sa+"&limit=1")
			if err != nil || len(pods) != 0 {
				return errors.New("cannot grant privileges to a service account with unverified pod use")
			}
		}
		if k.config.Charts == "" {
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
