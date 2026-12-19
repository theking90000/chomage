package delivery

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"time"

	"github.com/theking90000/chomage/applications/flux"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const releaseAccount = "chomage-release"
const rbac = "rbac.authorization.k8s.io/v1"

var (
	errRole          = errors.New("cannot establish an exclusively owned base binding for Helm access")
	errSourcePending = errors.New("waiting for the approved source before granting Application access")
)

// A standing policy never expands a Role. This capability exists only for
// the reviewed revision, object identity, current rules and chart source.
type roleConsent struct {
	uid, version, charts, revision string
	expires                        time.Time
}

func (k *client) authorize(ahead bool, changes []action, proposed []string, confirm Confirm) error {
	a := k.approval
	if ahead || len(changes) > 0 && a.readOnly {
		if confirm == nil || !confirm(k.config, k.revision, slices.Clone(proposed)) {
			return errors.New("changes require interactive approval or publication by the operator")
		}
		if len(changes) > 0 && a.readOnly {
			var err error
			a, err = a.authorizedOnce(k.config)
			if err != nil {
				return err
			}
		}
	}
	for _, change := range changes {
		if !change.upgrade {
			continue
		}
		if err := a.valid(k.config); err != nil {
			return err
		}
		detail := []string{
			change.description(),
			"Grant get, list, watch, create, patch, update and delete on applications.chomage.dev",
			"Service account " + k.config.GitOps.SyncNamespace + "/" + flux.Reconciler + " can publish Application resources for " + k.config.Charts,
			"The release account can manage workloads and Helm storage Secrets in " + k.config.GitOps.WorkloadNamespace,
		}
		if a.upgrade != nil || k.revision == "" || confirm == nil || !confirm(k.config, k.revision, detail) {
			return errors.New("Application permission expansion requires separate confirmation")
		}
		a.upgrade = &roleConsent{change.uid, change.resourceVersion, k.config.Charts, k.revision, time.Now().Add(5 * time.Minute)}
	}
	k.approval = a
	return nil
}

func (k client) permitted(a action) bool {
	p := k.approval.upgrade
	return p != nil && p.uid == a.uid && p.version == a.resourceVersion && p.charts == k.config.Charts &&
		p.revision == k.revision && time.Now().Before(p.expires)
}

func (k client) desired() []kubernetes.Object {
	objects := flux.BindingResources(k.config, k.approval.identity, k.approval.knownHosts)
	g := k.config.GitOps
	var secrets []kubernetes.Object
	encode := base64.StdEncoding.EncodeToString
	add := func(name string, data kubernetes.Fields) {
		secrets = append(secrets, kubernetes.Resource("v1", "Secret", g.SyncNamespace, name, kubernetes.Fields{"type": "Opaque", "immutable": true, "data": data}))
	}
	if len(k.clusterWriter) > 0 {
		add(flux.WriterSecret, kubernetes.Fields{"identity": encode(k.clusterWriter), "known_hosts": encode(k.approval.knownHosts), "repository": encode([]byte(g.Repository))})
	}
	if len(k.operatorIdentity) > 0 {
		add("chomage-operator-age", kubernetes.Fields{"identity": encode(k.operatorIdentity)})
	}
	if len(k.registryAuth) > 0 {
		secrets = append(secrets, flux.PullSecret(g.WorkloadNamespace, k.registryAuth))
		if k.config.PlatformRef() != "" {
			secrets = append(secrets, flux.PullSecret(intent.OperatorNamespace, k.registryAuth), flux.PullSecret(flux.CRDs, k.registryAuth))
		}
	}
	for i := range secrets {
		secrets[i].Metadata.Labels = map[string]string{flux.OwnerLabel: flux.Owner, flux.InstanceLabel: k.config.Cluster.Trust.SystemUID}
	}
	// Seed credentials only after the namespaces and the reader are verified.
	index := slices.IndexFunc(objects, func(o kubernetes.Object) bool { return o.Kind == "GitRepository" })
	return slices.Insert(objects, index, secrets...)
}

func key(o kubernetes.Object) string {
	return o.Kind + "/" + o.Metadata.Namespace + "/" + o.Metadata.Name
}

// Compare against the actual core renderer. Pin the sole allowed rule
// separately so a future renderer change cannot broaden this transition.
func (k client) review(o kubernetes.Object, live kubernetes.Fields) (*action, error) {
	a, err := k.inspect(o, live)
	if err == nil || k.config.Charts == "" || o.Kind != "Role" || o.Metadata.Name != flux.Reconciler ||
		o.APIVersion != rbac || o.Metadata.Namespace != k.config.GitOps.WorkloadNamespace {
		return a, err
	}
	base := k.config
	base.Charts = ""
	base.Applications = nil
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
	return o.Metadata.Name == flux.CRDInstaller || o.Metadata.Namespace == flux.CRDs || o.Kind == "Namespace" && o.Metadata.Name == flux.CRDs ||
		o.Kind == "Secret" && o.Metadata.Name == flux.RegistrySecret ||
		o.Metadata.Name == flux.OperatorSync || o.Metadata.Name == flux.Operator || o.Metadata.Name == flux.NetworkController || o.Kind == "HelmRepository" ||
		o.Metadata.Namespace == intent.OperatorNamespace || o.Kind == "Namespace" && o.Metadata.Name == intent.OperatorNamespace ||
		o.Metadata.Name == releaseAccount && (o.Kind == "ServiceAccount" || o.Kind == "Role" || o.Kind == "RoleBinding")
}

// Initial inspection reads every object before proposing a single write.
// Validate the observed dependencies independently of manifest order.
func (k *client) inspectAll(ctx context.Context, objects []kubernetes.Object) ([]action, error) {
	live, err := k.readAll(ctx, objects)
	if err != nil {
		return nil, err
	}
	return k.compareAll(ctx, objects, live)
}

func (k *client) compareAll(ctx context.Context, objects []kubernetes.Object, observed []kubernetes.Fields) ([]action, error) {
	k.uids = map[string]string{}
	var changes []action
	var upgrade *action
	for i, o := range objects {
		live := observed[i]
		a, err := k.review(o, live)
		if err != nil {
			return nil, err
		}
		if live != nil {
			k.uids[key(o)] = field(live, "metadata", "uid")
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
	apps, syncNS := k.config.GitOps.WorkloadNamespace, k.config.GitOps.SyncNamespace
	const platformSync = "Kustomization/" + intent.OperatorNamespace + "/" + intent.PlatformSource
	for _, pair := range []struct{ account, roles, name, consumer string }{
		{syncNS, apps, flux.Reconciler, "Kustomization/" + syncNS + "/" + flux.Binding},
		{apps, apps, releaseAccount, "HelmRepository/" + apps + "/" + flux.Binding},
		// The network controller is a separate Deployment in the same release.
		// Its service account is checked against that workload below.
		{intent.OperatorNamespace, apps, flux.NetworkController, ""},
		{intent.OperatorNamespace, apps, flux.Operator, platformSync},
		{intent.OperatorNamespace, intent.OperatorNamespace, intent.PlatformSource, platformSync},
		{intent.OperatorNamespace, flux.CRDs, intent.PlatformSource, platformSync},
		{flux.CRDs, flux.CRDs, flux.CRDInstaller, platformSync},
		{intent.OperatorNamespace, intent.OperatorNamespace, flux.OperatorInstaller, platformSync},
	} {
		role := k.uids["Role/"+pair.roles+"/"+pair.name] != ""
		bound := k.uids["RoleBinding/"+pair.roles+"/"+pair.name] != ""
		account := k.uids["ServiceAccount/"+pair.account+"/"+pair.name] != ""
		if bound && !role || role && !account || !bound && pair.consumer != "" && k.uids[pair.consumer] != "" {
			return nil, fmt.Errorf("%w, incomplete permissions for %s", errRole, pair.name)
		}
	}
	if k.uids["ClusterRoleBinding//"+flux.CRDInstaller] != "" {
		for _, dependency := range []string{"ClusterRole//", "ValidatingAdmissionPolicy//", "ValidatingAdmissionPolicyBinding//", "ServiceAccount/" + flux.CRDs + "/"} {
			if k.uids[dependency+flux.CRDInstaller] == "" {
				return nil, fmt.Errorf("%w, incomplete CRD installer boundary", errRole)
			}
		}
	}
	if k.uids["RoleBinding/"+syncNS+"/"+flux.OperatorSync] != "" && k.uids["Role/"+syncNS+"/"+flux.OperatorSync] == "" {
		return nil, errRole
	}
	if k.uids["RoleBinding/"+intent.OperatorNamespace+"/"+flux.SelfUpdate] != "" && k.uids["Role/"+intent.OperatorNamespace+"/"+flux.SelfUpdate] == "" {
		return nil, errRole
	}
	if upgrade != nil {
		if slices.ContainsFunc(changes, func(a action) bool { return !a.create || !releaseObject(a.object) }) {
			return nil, errRole
		}
		changes = append(changes, *upgrade)
	}
	if err := k.guardBindings(ctx, changes); err != nil {
		return nil, err
	}
	return changes, nil
}

// Namespaced Roles can be granted by any RoleBinding in the same namespace.
// Check the complete collection, including names outside our renderer, so a
// dormant foreign binding cannot inherit newly granted permissions.
func (k client) guardBindings(ctx context.Context, changes []action) error {
	g := k.config.GitOps
	apps := g.WorkloadNamespace
	if k.uids["Namespace//"+apps] == "" {
		return nil
	}
	if k.config.Charts == "" {
		// A surviving release-only object requires explicit review, even if
		// the reconciler Role itself has already returned to core rules.
		for _, o := range []kubernetes.Object{
			kubernetes.Resource("v1", "ServiceAccount", apps, releaseAccount, nil),
			kubernetes.Resource(rbac, "Role", apps, releaseAccount, nil),
			kubernetes.Resource("source.toolkit.fluxcd.io/v1", "HelmRepository", apps, flux.Binding, nil),
		} {
			if live, err := k.get(ctx, o); err != nil || live != nil {
				return errors.New("cannot establish core-only scope, review release resources")
			}
		}
	}
	// A dormant ClusterRoleBinding could silently grant a different
	// principal access as soon as the new installer role is created.
	if slices.ContainsFunc(changes, func(a action) bool { return a.create && a.object.Kind == "ClusterRole" }) {
		bindings, err := k.list(ctx, rbac, "ClusterRoleBinding", "/apis/"+rbac+"/clusterrolebindings")
		if err != nil {
			return err
		}
		for _, b := range bindings {
			if field(b, "roleRef", "name") == flux.CRDInstaller {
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
			if field(b, "roleRef", "name") == flux.OperatorSync &&
				(field(b, "metadata", "name") != flux.OperatorSync || field(b, "metadata", "uid") != k.uids["RoleBinding/"+g.SyncNamespace+"/"+flux.OperatorSync]) {
				return errRole
			}
		}
	}
	// A waiting HelmRelease or binding must not inherit the installer identity.
	for _, space := range []string{intent.OperatorNamespace, flux.CRDs} {
		if k.uids["Namespace//"+space] == "" {
			continue
		}
		objects := k.desired()
		releases, err := k.list(ctx, "helm.toolkit.fluxcd.io/v2", "HelmRelease", "/apis/helm.toolkit.fluxcd.io/v2/namespaces/"+space+"/helmreleases")
		if err != nil {
			return err
		}
		name, installer := flux.Operator, flux.OperatorInstaller
		if space == flux.CRDs {
			name, installer = flux.CRDs, flux.CRDInstaller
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
	accounts := [][2]string{{g.SyncNamespace, flux.Reconciler}, {apps, releaseAccount}, {intent.OperatorNamespace, flux.Operator}, {intent.OperatorNamespace, flux.NetworkController}, {intent.OperatorNamespace, flux.OperatorInstaller}, {intent.OperatorNamespace, intent.PlatformSource}, {flux.CRDs, flux.CRDInstaller}}
	if name, _, ok := k.config.RepositoryClient(); ok {
		accounts = append(accounts, [2]string{g.SyncNamespace, flux.RepositoryBinding}, [2]string{flux.RepositoryNamespace, flux.RepositoryInstaller}, [2]string{flux.RepositoryNamespace, name})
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
		if name == flux.Reconciler || name == releaseAccount || name == flux.Operator || name == flux.NetworkController {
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
		if field(o, "roleRef", "kind") == "Role" && (role == flux.Reconciler || role == releaseAccount || role == flux.Operator || role == flux.NetworkController) {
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
	for _, name := range []string{flux.Reconciler, releaseAccount, flux.Operator, flux.NetworkController} {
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
		// the ordinary Helm and Git impersonation accounts unchanged.
		if a.object.Metadata.Name == flux.OperatorSync || !a.create && a.object.Kind == "Role" &&
			(a.object.Metadata.Name == flux.Operator || a.object.Metadata.Name == flux.NetworkController) {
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
		principals := [][2]string{{g.SyncNamespace, flux.Reconciler}, {apps, releaseAccount}}
		if k.config.PlatformRef() != "" {
			fresh := k.uids["Kustomization/"+intent.OperatorNamespace+"/"+intent.PlatformSource] == ""
			if fresh {
				principals = append(principals, [2]string{intent.OperatorNamespace, flux.Operator}, [2]string{intent.OperatorNamespace, flux.OperatorInstaller}, [2]string{intent.OperatorNamespace, intent.PlatformSource})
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
			if ns == apps && k.config.Charts == "" {
				continue
			}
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

func (k client) list(ctx context.Context, api, kind, path string) ([]kubernetes.Fields, error) {
	b, err := k.call(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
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
