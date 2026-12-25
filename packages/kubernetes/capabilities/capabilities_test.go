package capabilities

import (
	"maps"
	"testing"

	"github.com/theking90000/chomage/packages/authorization"
)

func TestNamespacedOperations(t *testing.T) {
	for _, test := range []struct {
		verb   string
		object bool
	}{
		{Get, true}, {Update, true}, {Patch, true}, {Delete, true},
		{List, false}, {Watch, false}, {Create, false}, {DeleteCollection, false},
	} {
		for _, namespace := range []string{"", "production"} {
			for _, name := range []string{"", "frontend"} {
				op := Operation{test.verb, Target{Resource: "deployments.apps", Namespace: namespace, Name: name}}
				fields := map[string]string{"resource": "deployments.apps"}
				if namespace != "" {
					fields["namespace"] = namespace
				}
				if name != "" {
					fields["name"] = name
				}
				wire := authorization.Capability{Action: "kubernetes.chomage.dev/v1/" + test.verb, Target: fields}
				want := test.object || name == ""
				c, encoded := op.Capability(Namespaced)
				got, decoded := Parse(wire, Namespaced)
				if encoded != want || decoded != want || want && (!wire.Equal(c) || got != op) {
					t.Errorf("%+v: encoded (%+v, %v), parsed (%+v, %v)", op, c, encoded, got, decoded)
				}
			}
		}
	}
}

func TestResourceIdentity(t *testing.T) {
	for _, test := range []struct {
		resource, plural, group string
		scope                   Scope
	}{
		{"pods", "pods", "", Namespaced},
		{"nodes", "nodes", "", ClusterScoped},
		{"jobs.batch", "jobs", "batch", Namespaced},
		{"customresourcedefinitions.apiextensions.k8s.io", "customresourcedefinitions", "apiextensions.k8s.io", ClusterScoped},
		{"reports.future.example", "reports", "future.example", Namespaced},
	} {
		target := Target{Resource: test.resource}
		if plural, group := target.SplitResource(); plural != test.plural || group != test.group {
			t.Errorf("%s split into %q and %q", test.resource, plural, group)
		}
		op := Operation{Get, target}
		c, ok := op.Capability(test.scope)
		if !ok || !maps.Equal(c.Target, map[string]string{"resource": test.resource}) {
			t.Fatalf("unexpected resource identity: %+v", c)
		}
		c.Target["namespace"] = "production"
		if _, ok := Parse(c, test.scope); ok != (test.scope == Namespaced) {
			t.Errorf("incorrect scope for %s", test.resource)
		}
	}
}

func TestSubresource(t *testing.T) {
	c := authorization.Capability{
		Action: "kubernetes.chomage.dev/v1/patch",
		Target: map[string]string{"resource": "deployments.apps", "namespace": "production", "subresource": "status"},
	}
	op, ok := Parse(c, Namespaced)
	if !ok || op.Verb != Patch || op.Target.Subresource != "status" {
		t.Fatal(op)
	}
	again, ok := op.Capability(Namespaced)
	if !ok || !c.Equal(again) {
		t.Fatal(again)
	}
	delete(c.Target, "subresource")
	main, ok := Parse(c, Namespaced)
	if !ok || main.Target.Subresource != "" || again.Equal(c) {
		t.Fatal("lost subresource distinction")
	}
}

func TestInvalidCapabilities(t *testing.T) {
	var unknown Scope
	if _, ok := (Operation{Get, Target{Resource: "pods"}}).Capability(unknown); ok {
		t.Fatal("accepted unspecified resource scope")
	}
	for _, action := range []string{"get", "kubernetes.chomage.dev/v2/get", "resources.chomage.dev/v1/get", ActionPrefix + "Get", ActionPrefix + "bind", ActionPrefix + "*"} {
		if _, ok := Parse(authorization.Capability{Action: action, Target: map[string]string{"resource": "pods"}}, Namespaced); ok {
			t.Errorf("accepted action %q", action)
		}
	}
	reject := func(fields map[string]string) {
		t.Helper()
		if _, ok := Parse(authorization.Capability{Action: ActionPrefix + Get, Target: fields}, Namespaced); ok {
			t.Errorf("accepted target %v", fields)
		}
	}
	reject(nil)
	reject(map[string]string{"namespace": "production"})
	for _, key := range []string{"cluster", "group", "version", "apiVersion", "Resource", "extra"} {
		reject(map[string]string{"resource": "pods", key: "value"})
	}
	for _, key := range []string{"resource", "name", "namespace", "subresource"} {
		for _, value := range []string{"", "*", "a?", "[ab]", "a/b", "a b"} {
			fields := map[string]string{"resource": "pods"}
			fields[key] = value
			reject(fields)
		}
	}
	for _, resource := range []string{".apps", "pods.", "jobs..batch", "deployments.apps/v1", "pods/status"} {
		reject(map[string]string{"resource": resource})
	}
}
