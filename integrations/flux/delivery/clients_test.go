package delivery

import (
	"slices"
	"strings"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
)

func TestClientLifecycle(t *testing.T) {
	c := demo(t)
	const name = "console"
	pin := "sha256:" + strings.Repeat("a", 64)
	c.Registries = map[string]intent.Registry{"main": {Repository: "registry.example.org/team"}}
	c.Applications = map[string]intent.Application{name: {Package: intent.Package{Registry: "main", Name: "console"}, Version: "1.0.0"}}
	bindings := flux.BindingResources(c, nil, nil)
	sync := serverObject(t, bindings[len(bindings)-1])
	rules := []intent.PermissionRule{{APIGroups: []string{intent.EditorGroup}, Resources: []string{"permissions"}, Verbs: []string{"get", "patch"}}}
	c.Permissions = map[string]intent.Permission{"manage": {Application: name, Rules: rules}}
	bindings = flux.BindingResources(c, nil, nil)
	change, err := compareObject(c, bindings[len(bindings)-1], sync)
	must(t, err)
	if change == nil || len(change.patch) != 3 || change.patch[2]["path"] != "/spec/patches" {
		t.Fatal("missing isolation update")
	}
	child(sync, "spec")["patches"] = []any{}
	if _, err := compareObject(c, bindings[len(bindings)-1], sync); err == nil {
		t.Fatal("accepted foreign filters")
	}

	plan := func(pin string) clientPlan {
		return clientPlan{name: name, pin: pin, objects: flux.ClientResources(c, name, pin, nil)}
	}
	p := plan(pin)
	live := make([]obj, len(p.objects))
	must(t, p.compare(c, live))
	if len(p.grant) != 2 || len(p.install) != len(live)-2 || len(p.remove) != 0 {
		t.Fatal("incorrect initial grant")
	}
	for i, o := range p.objects {
		live[i] = serverObject(t, o)
	}
	p = plan(pin)
	must(t, p.compare(c, live))
	if len(p.grant)+len(p.install)+len(p.remove) != 0 {
		t.Fatal("client failed to converge")
	}
	p = plan("sha256:" + strings.Repeat("b", 64))
	must(t, p.compare(c, live))
	if len(p.remove) != 1 || len(p.grant) != 1 || len(p.install) != 1 || !strings.Contains(p.install[0].description(), p.pin) {
		t.Fatal("chart replacement must show the digest and suspend the old binding")
	}
	rules[0].Verbs = []string{"get"}
	p = plan(pin)
	must(t, p.compare(c, live))
	if len(p.remove) != 1 || p.remove[0].object.Kind != "RoleBinding" || len(p.grant) != 2 || p.grant[0].patch[2]["path"] != "/rules" || !p.grant[1].create {
		t.Fatal("did not withdraw old access before changing rules")
	}
	c.Permissions = nil
	p = plan("")
	// The withdrawal inventory also looks for an optional private pull Secret.
	for i, o := range p.objects {
		if o.Kind == "Secret" {
			live = slices.Insert(live, i, nil)
			break
		}
	}
	must(t, p.compare(c, live))
	if len(p.remove) != len(live)-2 || !isClientGrant(p.remove[0].object) || p.remove[0].object.Kind != "RoleBinding" || p.remove[2].object.Kind != "HelmRelease" {
		t.Fatal("unsafe withdrawal order")
	}
	child(live[len(live)-1], "roleRef")["name"] = "other"
	p = plan("")
	if err := p.compare(c, live); err == nil {
		t.Fatal("accepted foreign binding for removal")
	}
}
