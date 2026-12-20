package delivery

import (
	"context"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
)

func TestPermissionLifecycle(t *testing.T) {
	c := demo(t)
	const name = "read"
	rules := []intent.PermissionRule{{APIGroups: []string{intent.EditorGroup}, Resources: []string{"permissions"}, Verbs: []string{"get"}}}
	c.Permissions = map[string]intent.Permission{name: {Application: "console", Rules: rules}}
	k := client{config: c, uids: map[string]string{}}
	live := map[string]obj{}
	plan := func() workloadPlan {
		t.Helper()
		var p workloadPlan
		must(t, k.planGrant(name, live, &p))
		return p
	}
	initial := plan()
	if len(initial.apply) != 2 || initial.apply[0].object.Kind != "Role" || initial.apply[1].object.Kind != "RoleBinding" {
		t.Fatal("incorrect initial permissions")
	}
	for _, a := range initial.apply {
		live[key(a.object)] = serverObject(t, a.object)
	}
	if p := plan(); len(p.apply)+len(p.remove) != 0 {
		t.Fatal("converged grant changed")
	}
	rules[0].Verbs = []string{"get", "patch"}
	p := plan()
	if len(p.apply) != 1 || p.apply[0].patch[2]["path"] != "/rules" || len(p.remove) != 0 {
		t.Fatal("expected one conditional rules change")
	}
	k.config.Permissions[name] = intent.Permission{Application: "second", Rules: rules}
	if p := plan(); len(p.remove) != 1 || p.remove[0].object.Kind != "RoleBinding" || len(p.apply) != 2 || !p.apply[1].create {
		t.Fatal("old subject could inherit the new rules")
	}
	delete(k.config.Permissions, name)
	if p := plan(); len(p.remove) != 2 || len(p.apply) != 0 {
		t.Fatal("orphaned editor grant")
	}
	delete(child(child(live[key(initial.apply[0].object)], "metadata"), "labels"), flux.OwnerLabel)
	if err := k.planGrant(name, live, &workloadPlan{}); err == nil {
		t.Fatal("removed unowned grant")
	}
}

// Observe the same running application before, during and after a grant.
func TestStableApplicationIdentity(t *testing.T) {
	k, api := fixture(t, "complete", oci)
	const name = "console"
	k.config.Applications[name] = intent.Application{Package: intent.Package{Registry: "packages", Name: "console"}, Version: "1.0.0"}
	k.config.Registries = map[string]intent.Registry{"packages": {Repository: "registry.example.org/team"}}
	ns := intent.ApplicationNamespace(name)
	k.uids = map[string]string{}
	secret := flux.PullSecret(ns, nil)
	api.expected[key(secret)] = secret
	lists := map[string][]byte{}
	for _, o := range flux.ApplicationResources(k.config, name, nil) {
		api.expected[key(o)] = o
		api.live[key(o)] = serverObject(t, o)
		if o.Kind == "Role" || o.Kind == "RoleBinding" {
			lists[collection(o)] = encode(t, obj{"apiVersion": rbac, "kind": o.Kind + "List", "metadata": obj{}, "items": []obj{api.live[key(o)]}})
		}
	}
	k.request = func(ctx context.Context, method, path string, body []byte) ([]byte, error) {
		if data, ok := lists[path]; ok && method == "GET" {
			return data, nil
		}
		return api.run(ctx, method, path, body)
	}
	grant := map[string]intent.Permission{
		"reader": {Application: name, Rules: []intent.PermissionRule{{
			APIGroups: []string{intent.EditorGroup}, Resources: []string{"applications"}, Verbs: []string{"list"},
		}}},
	}
	for _, permissions := range []map[string]intent.Permission{nil, grant, nil} {
		k.config.Permissions = permissions
		var p workloadPlan
		must(t, k.planApplication(t.Context(), name, true, &p))
		if len(p.apply)+len(p.remove) != 0 || p.pending != "" {
			t.Fatal("permission changed the application inventory")
		}
	}
	delete(k.config.Applications, name)
	var p workloadPlan
	must(t, k.planApplication(t.Context(), name, true, &p))
	if p.pending == "" || len(p.remove) != 0 {
		t.Fatal("withdrew the installer during Helm uninstall")
	}
	must(t, k.planApplication(t.Context(), name, false, &p))
	for _, a := range p.remove {
		if a.object.Kind == "Namespace" {
			t.Fatal("attempted namespace deletion")
		}
	}
	if len(p.remove) != 4 {
		t.Fatal("did not retire both accounts and the installer grant")
	}
}
