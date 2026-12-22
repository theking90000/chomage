package delivery

import (
	"context"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/editor/api"
	"github.com/theking90000/chomage/configuration/intent"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func TestPermissionLifecycle(t *testing.T) {
	c := demo(t)
	const name = "read"
	rules := []editorapi.PermissionRule{{APIGroups: []string{intent.EditorGroup}, Resources: []string{"permissions"}, Verbs: []string{"get"}}}
	c.Permissions = map[string]editorapi.Permission{name: {Application: "console", Rules: rules}}
	k := client{config: c, uids: map[string]string{}}
	live := map[string]obj{}
	uid := ""
	plan := func() permissionPlan {
		t.Helper()
		var p permissionPlan
		must(t, k.planGrant(name, uid, live, &p))
		return p
	}
	if p := plan(); len(p.pending) == 0 || len(p.apply) != 0 {
		t.Fatal("granted access before observing the live Application")
	}
	uid = "11223344-5566-7788-9900-aabbccddeeff"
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
	oldUID := uid
	uid = "30384f4d-bd1f-46a9-9b06-128ec2fae63d"
	if p := plan(); len(p.remove) != 1 || p.remove[0].object.Kind != "RoleBinding" || len(p.apply) != 1 || !p.apply[0].create {
		t.Fatal("recreated application inherited its predecessor's grant")
	}
	uid = oldUID
	rules[0].Verbs = []string{"get", "patch"}
	p := plan()
	if len(p.apply) != 1 || p.apply[0].patch[2]["path"] != "/rules" || len(p.remove) != 0 {
		t.Fatal("expected one conditional rules change")
	}
	k.config.Permissions[name] = editorapi.Permission{Application: "second", Rules: rules}
	if p := plan(); len(p.remove) != 1 || p.remove[0].object.Kind != "RoleBinding" || len(p.apply) != 2 || !p.apply[1].create {
		t.Fatal("old subject could inherit the new rules")
	}
	uid = ""
	if p := plan(); len(p.remove) != 1 || p.remove[0].object.Kind != "RoleBinding" || len(p.apply) != 0 || len(p.pending) == 0 {
		t.Fatal("retained the previous application's grant while the new target was missing")
	}
	delete(k.config.Permissions, name)
	if p := plan(); len(p.remove) != 2 || len(p.apply) != 0 {
		t.Fatal("orphaned editor grant")
	}
	delete(child(child(live[key(initial.apply[0].object)], "metadata"), "labels"), flux.OwnerLabel)
	if err := k.planGrant(name, uid, live, &permissionPlan{}); err == nil {
		t.Fatal("removed unowned grant")
	}
}

func TestPermissionApplicationObservation(t *testing.T) {
	c := demo(t)
	c.Applications["console"] = coreapi.Application{Namespace: "isolated", Package: coreapi.Package{Registry: "packages", Name: "console"}, Version: "1.0.0"}
	c.Permissions = map[string]editorapi.Permission{"read": {Application: "console", Rules: []editorapi.PermissionRule{{APIGroups: []string{intent.CoreGroup}, Resources: []string{"applications"}, Verbs: []string{"get"}}}}}
	ns := coreapi.DefaultWorkloads
	app := kubernetes.Resource(intent.APIVersion("Application"), "Application", ns, "console", obj{"spec": obj{"namespace": "isolated", "package": obj{"registry": "packages", "name": "console"}, "version": "1.0.0"}})
	app.Metadata.Labels = map[string]string{"kustomize.toolkit.fluxcd.io/name": flux.Binding, "kustomize.toolkit.fluxcd.io/namespace": coreapi.DefaultSync}
	live := serverObject(t, app)
	k := client{config: c, uids: map[string]string{"Namespace//" + ns: "present"}, request: func(_ context.Context, method, path string, _ []byte) ([]byte, error) {
		if method != "GET" || path != collection(app)+"/console" {
			t.Errorf("unexpected request %s %s", method, path)
		}
		return encode(t, live), nil
	}}
	uids, err := k.permissionApplications(t.Context())
	if err != nil || uids["console"] != field(live, "metadata", "uid") {
		t.Fatal("did not resolve live application", err)
	}
	child(live, "spec")["version"] = "1.0.1"
	uids, err = k.permissionApplications(t.Context())
	if err != nil || uids["console"] != "" {
		t.Fatal("unexpected application version authorized", err)
	}
	delete(child(live, "metadata"), "labels")
	if _, err = k.permissionApplications(t.Context()); err == nil {
		t.Fatal("accepted application without Flux ownership")
	}
}
