package delivery

import (
	"github.com/theking90000/chomage/configuration/intent"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"testing"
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
