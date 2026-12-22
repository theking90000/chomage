package delivery

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/distribution"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func TestKubernetesAccessLifecycle(t *testing.T) {
	ctx := t.Context()
	k, f := fixture(t, "complete", false)
	k.uids = map[string]string{"Namespace//" + coreapi.DefaultWorkloads: "present"}
	rules := []coreapi.KubernetesRule{
		{Namespaces: []string{"dev", "qa"}, APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get"}},
		{Namespaces: []string{"dev"}, APIGroups: []string{"apps"}, Resources: []string{"deployments/scale"}, Verbs: []string{"patch"}},
	}
	const name = "alice"
	k.config.KubernetesAccess = map[string]coreapi.KubernetesAccess{name: {Rules: rules}}
	must(t, k.bindScope())
	declaration := accessDeclaration(k.config, name)
	declaration.Metadata.Labels = map[string]string{"kustomize.toolkit.fluxcd.io/name": flux.Binding, "kustomize.toolkit.fluxcd.io/namespace": coreapi.DefaultSync}
	f.expected[key(declaration)] = declaration
	sync := func() {
		f.live[key(declaration)] = serverObject(t, accessDeclaration(k.config, name))
		child(f.live[key(declaration)], "metadata")["labels"] = child(serverObject(t, declaration), "metadata")["labels"]
	}
	plan := func() permissionPlan {
		t.Helper()
		p, err := k.accessChanges(ctx)
		must(t, err)
		if len(f.writes) != 0 {
			t.Fatal("plan wrote to the cluster")
		}
		return p
	}
	if p := plan(); len(p.pending) == 0 || len(p.apply) != 0 {
		t.Fatal("granted before Flux")
	}
	sync()
	p := plan()
	if len(p.apply) != 4 || len(p.pending) != 0 {
		t.Fatal("expected exactly one pair per namespace", p.pending)
	}
	for _, a := range p.apply {
		o := a.object
		if !a.create || (o.Kind != "Role" && o.Kind != "RoleBinding") {
			t.Fatal("unexpected grant scope")
		}
		f.expected[key(o)] = o
		f.live[key(o)] = serverObject(t, o)
	}
	const role = "Role/dev/chomage-access-alice"
	const binding = "RoleBinding/dev/chomage-access-alice"
	if len(f.live[role]["rules"].([]any)) != 2 {
		t.Fatal("lost a rule")
	}
	if p := plan(); len(p.remove)+len(p.apply) != 0 {
		t.Fatal("not converged")
	}
	uid, err := k.verifyUser(ctx, name)
	must(t, err)
	if uid != field(f.live[key(declaration)], "metadata", "uid") {
		t.Fatal("wrong client identity")
	}
	rules[0].Namespaces = []string{"dev"}
	rules[0].Verbs = []string{"list"}
	if k.checkScope() == nil {
		t.Fatal("scope did not bind access declarations")
	}
	if p := plan(); len(p.pending) == 0 || len(p.remove)+len(p.apply) != 0 {
		t.Fatal("used stale declaration")
	}
	sync()
	p = plan()
	if len(p.remove) != 2 || p.remove[0].object.Kind != "RoleBinding" || p.remove[0].object.Metadata.Namespace != "qa" ||
		len(p.apply) != 1 || p.apply[0].patch[2]["path"] != "/rules" {
		t.Fatal("incorrect RBAC changes")
	}
	if _, err := k.verifyUser(ctx, name); err == nil {
		t.Fatal("accepted obsolete grants")
	}
	for _, a := range p.remove {
		delete(f.live, key(a.object))
	}
	f.live[role] = serverObject(t, p.apply[0].object)
	child(f.live[key(declaration)], "metadata")["uid"] = "30384f4d-bd1f-46a9-9b06-128ec2fae63d"
	if p := plan(); len(p.remove) != 1 || key(p.remove[0].object) != binding || len(p.apply) != 1 || !p.apply[0].create {
		t.Fatal("recreated identity inherited old grant")
	}
	sync()
	old := f.live[role]
	delete(f.live, role)
	if p := plan(); len(p.remove) != 1 || key(p.remove[0].object) != binding || len(p.apply) != 2 {
		t.Fatal("recreated role under a standing binding")
	}
	f.live[role] = old
	delete(k.config.KubernetesAccess, name)
	if p := plan(); len(p.remove) != 2 || len(p.apply) != 0 {
		t.Fatal("failed to withdraw final grant")
	}
	delete(child(child(f.live[role], "metadata"), "labels"), flux.OwnerLabel)
	if _, err := k.accessChanges(ctx); err == nil {
		t.Fatal("removed foreign grant")
	}
}

func TestKubernetesAccessInventoryRefusals(t *testing.T) {
	k, f := fixture(t, "complete", false)
	f.incomplete = true
	if _, err := k.accessChanges(t.Context()); err == nil {
		t.Fatal("incomplete RBAC list")
	}
	k.request = func(ctx context.Context, method, path string, body []byte) ([]byte, error) {
		if path == "/apis/"+rbac+"/rolebindings" {
			return encode(t, obj{"kind": "RoleBindingList", "apiVersion": rbac, "metadata": obj{}, "items": []obj{{
				"metadata": obj{"namespace": "qa", "name": "rogue"}, "roleRef": obj{"kind": "Role", "name": accessPrefix + "alice"},
			}}}), nil
		}
		return f.run(ctx, method, path, body)
	}
	f.incomplete = false
	if _, err := k.accessChanges(t.Context()); err == nil {
		t.Fatal("missed alternate binding")
	}
}

func TestRejectDriftedControllerAndInstallerGrants(t *testing.T) {
	k, f := fixture(t, "complete", false)
	k.config.Registries = map[string]coreapi.Registry{"packages": {Repository: "registry.example.org/chomage"}}
	k.config.Applications = map[string]coreapi.Application{coreapi.PlatformName: testPlatform()}
	for _, o := range k.desired() {
		f.expected[key(o)] = o
		f.live[key(o)] = serverObject(t, o)
	}
	ctx := t.Context()
	_, err := k.inspectAll(ctx, k.desired())
	must(t, err)
	role := f.live["Role/chomage-sync/"+flux.OperatorSync]
	rule := role["rules"].([]any)[0].(obj)
	rule["verbs"] = []any{"patch"}
	if _, err := k.inspectAll(ctx, k.desired()); err == nil {
		t.Fatal("accepted drifted operator grant")
	}
	rule["verbs"] = []any{"get"}
	for _, name := range []string{flux.CRDInstaller, flux.PermissionRules} {
		if name == flux.PermissionRules && !distribution.Includes("editor") {
			continue
		}
		policy := "ValidatingAdmissionPolicyBinding//" + name
		binding := f.live[policy]
		delete(f.live, policy)
		if _, err := k.inspectAll(ctx, k.desired()); err == nil {
			t.Fatal("accepted an active CRD installer without admission", name)
		}
		f.live[policy] = binding
	}
	// A larger local catalog cannot authorize expansion of an existing grant.
	installer := f.live["ClusterRole//"+flux.CRDInstaller]
	for _, entry := range installer["rules"].([]any) {
		rule := entry.(obj)
		if names, ok := rule["resourceNames"].([]any); ok {
			rule["resourceNames"] = names[:len(names)-1]
			if _, err := k.inspectAll(ctx, k.desired()); err == nil {
				t.Fatal("silently expanded the CRD installer scope")
			}
			rule["resourceNames"] = names
		}
	}
	// A foreign binding must block the initial grant of the installer role.
	for _, id := range []string{
		"ClusterRole//" + flux.CRDInstaller, "ClusterRoleBinding//" + flux.CRDInstaller,
		"Kustomization/" + intent.PlatformNamespace + "/" + intent.CRDSource,
		"Kustomization/" + intent.PlatformNamespace + "/" + intent.PlatformSource,
	} {
		delete(f.live, id)
	}
	_, err = k.inspectAll(ctx, k.desired())
	must(t, err)
	rogue := kubernetes.Resource(rbac, "ClusterRoleBinding", "", "rogue", obj{"roleRef": obj{"kind": "ClusterRole", "name": flux.CRDInstaller}})
	f.expected[key(rogue)] = rogue
	f.live[key(rogue)] = serverObject(t, rogue)
	if _, err := k.inspectAll(ctx, k.desired()); !errors.Is(err, errRole) {
		t.Fatal("accepted alternate installer binding", err)
	}
}

func TestKubernetesAccessClusterRole(t *testing.T) {
	ctx := t.Context()
	k, f := fixture(t, "complete", false)
	k.uids = map[string]string{"Namespace//" + coreapi.DefaultWorkloads: "present"}
	const name = "alice"
	const id = "ClusterRoleBinding//chomage-access-alice"
	k.config.KubernetesAccess = map[string]coreapi.KubernetesAccess{}
	sync := func(role string) {
		k.config.KubernetesAccess[name] = coreapi.KubernetesAccess{ClusterRole: role}
		o := accessDeclaration(k.config, name)
		o.Metadata.Labels = map[string]string{"kustomize.toolkit.fluxcd.io/name": flux.Binding, "kustomize.toolkit.fluxcd.io/namespace": coreapi.DefaultSync}
		f.expected[key(o)] = o
		f.live[key(o)] = serverObject(t, o)
	}
	plan := func() permissionPlan {
		t.Helper()
		p, err := k.accessChanges(ctx)
		must(t, err)
		return p
	}
	sync("cluster-admin")
	p := plan()
	if len(p.apply) != 1 || key(p.apply[0].object) != id || !strings.Contains(p.apply[0].description(), "cluster-admin") {
		t.Fatal("missing explicit cluster grant")
	}
	f.expected[id] = p.apply[0].object
	must(t, k.bindScope())
	must(t, k.applyOnce(ctx, p.apply[0]))
	uid, err := k.verifyUser(ctx, name)
	must(t, err)
	binding := f.live[id]
	if field(binding, "roleRef", "name") != "cluster-admin" || field(binding["subjects"].([]any)[0].(obj), "name") != coreapi.KubernetesUser(uid) {
		t.Fatal("wrong client or role")
	}
	sync("view")
	if _, err := k.verifyUser(ctx, name); err == nil {
		t.Fatal("exported before admin revocation")
	}
	p = plan()
	if len(p.remove) != 1 || key(p.remove[0].object) != id || len(p.apply) != 1 || !p.apply[0].create {
		t.Fatal("immutable roleRef must be replaced")
	}
	delete(f.live, id)
	if p := plan(); len(p.remove) != 0 || len(p.apply) != 1 {
		t.Fatal("interrupted replacement did not resume")
	}
	f.live[id] = serverObject(t, p.apply[0].object)
	if field(f.live[id], "roleRef", "name") != "view" {
		t.Fatal("wrong replacement")
	}
	if _, err := k.verifyUser(ctx, name); err != nil {
		t.Fatal(err)
	}
	k.config.KubernetesAccess[name] = coreapi.KubernetesAccess{Rules: []coreapi.KubernetesRule{{Namespaces: []string{"dev"}, APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get"}}}}
	decl := accessDeclaration(k.config, name)
	f.live[key(decl)]["spec"] = serverObject(t, decl)["spec"]
	if p := plan(); len(p.remove) != 1 || key(p.remove[0].object) != id || len(p.apply) != 2 {
		t.Fatal("retained cluster grant after narrowing scope")
	}
	delete(k.config.KubernetesAccess, name)
	if p := plan(); len(p.remove) != 1 || key(p.remove[0].object) != id || len(p.apply) != 0 {
		t.Fatal("missed last cluster binding")
	}
	delete(child(child(f.live[id], "metadata"), "labels"), flux.OwnerLabel)
	if _, err := k.accessChanges(ctx); err == nil {
		t.Fatal("removed foreign cluster binding")
	}
}
