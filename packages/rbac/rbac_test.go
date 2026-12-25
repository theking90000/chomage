package rbac

import (
	"io"
	"reflect"
	"slices"
	"testing"

	v1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic/fake"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/authorization"
	"github.com/theking90000/chomage/packages/kubernetes-capabilities"
)

func testProjection(namespace string) projection {
	return projection{
		capability: authorization.Capability{
			Action: capabilities.ActionPrefix + capabilities.List,
			Target: map[string]string{"resource": "reports.reports.example", "namespace": namespace},
		},
		scope:      capabilities.Namespaced,
		account:    types.NamespacedName{Namespace: "inventory", Name: "inventory-reader"},
		descriptor: []byte("assignment-" + namespace),
	}
}

func testPair(t *testing.T, input projection) pair {
	t.Helper()
	p, err := input.pair()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestNativePair(t *testing.T) {
	p := testPair(t, testProjection("data"))
	if p.role.Name == "" || p.role.Name != p.binding.Name || p.role.Namespace != "data" || p.binding.Namespace != "data" {
		t.Fatal("inconsistent RBAC pair")
	}
	rule := v1.PolicyRule{Verbs: []string{"list"}, APIGroups: []string{"reports.example"}, Resources: []string{"reports"}}
	subject := v1.Subject{Kind: "ServiceAccount", Namespace: "inventory", Name: "inventory-reader"}
	if !reflect.DeepEqual(p.role.Rules, []v1.PolicyRule{rule}) || !slices.Equal(p.binding.Subjects, []v1.Subject{subject}) ||
		p.binding.RoleRef != (v1.RoleRef{APIGroup: v1.GroupName, Kind: "Role", Name: p.role.Name}) {
		t.Fatal("broadened projection")
	}
	patch := testProjection("data")
	patch.capability.Action = capabilities.ActionPrefix + capabilities.Patch
	patch.capability.Target["subresource"] = "status"
	patch.capability.Target["name"] = "only"
	status := testPair(t, patch).role.Rules[0]
	if !slices.Equal(status.Resources, []string{"reports/status"}) || !slices.Equal(status.ResourceNames, []string{"only"}) {
		t.Fatal("wrong restriction")
	}
	replacement := testProjection("data")
	replacement.descriptor = []byte("replacement")
	other := testPair(t, replacement)
	if other.role.Name == p.role.Name || other.binding.RoleRef.Name == p.role.Name {
		t.Fatal("reused role")
	}
}

func TestCoreResource(t *testing.T) {
	input := testProjection("production")
	input.capability.Action = capabilities.ActionPrefix + capabilities.Get
	input.capability.Target["resource"] = "pods"
	p := testPair(t, input)
	want := v1.PolicyRule{Verbs: []string{"get"}, APIGroups: []string{""}, Resources: []string{"pods"}}
	if !reflect.DeepEqual(p.role.Rules, []v1.PolicyRule{want}) {
		t.Fatal(p.role.Rules)
	}
}

func TestRejectUnrepresentableProjection(t *testing.T) {
	for _, test := range []struct {
		name string
		edit func(*projection)
	}{
		{"unknown field", func(p *projection) { p.capability.Target["cluster"] = "primary" }},
		{"invalid name restriction", func(p *projection) { p.capability.Target["name"] = "only" }},
		{"all namespaces", func(p *projection) { delete(p.capability.Target, "namespace") }},
		{"cluster scoped", func(p *projection) {
			p.scope = capabilities.ClusterScoped
			p.capability.Target = map[string]string{"resource": "nodes"}
		}},
		{"missing assignment", func(p *projection) { p.descriptor = nil }},
	} {
		t.Run(test.name, func(t *testing.T) {
			input := testProjection("data")
			test.edit(&input)
			if _, err := project([]projection{input}, nil); err == nil {
				t.Fatal("accepted authorization")
			}
			if _, err := project(nil, []projection{input}); err == nil {
				t.Fatal("accepted withdrawal")
			}
		})
	}
}

func TestLifecycle(t *testing.T) {
	p := testPair(t, testProjection("data"))
	live := observed{}
	want := intent{pair: p}
	step := func(verb, resource string) difference {
		t.Helper()
		d, status := live.compare(want)
		if status.State != base.Pending || d.Verb != verb || d.Resource != resource {
			t.Fatalf("want %s %s, got %+v %v", verb, resource, d, status)
		}
		return d
	}
	step("create", "roles")
	live.role = p.role.DeepCopy()
	live.role.UID, live.role.ResourceVersion = "role", "1"
	step("create", "rolebindings")
	live.binding = p.binding.DeepCopy()
	live.binding.UID, live.binding.ResourceVersion = "binding", "2"
	if _, status := live.compare(want); status.State != base.Converged {
		t.Fatal(status)
	}
	want.retire = true
	for _, resource := range []string{"rolebindings", "roles"} {
		opts := step("delete", resource).deletion()
		var obj metav1.Object = live.role
		if resource == "rolebindings" {
			obj = live.binding
			live.binding = nil
		} else {
			live.role = nil
		}
		if *opts.Preconditions.UID != obj.GetUID() || *opts.Preconditions.ResourceVersion != obj.GetResourceVersion() || *opts.PropagationPolicy != metav1.DeletePropagationBackground {
			t.Fatal("unsafe deletion")
		}
	}
	if _, status := live.compare(want); status.State != base.Converged {
		t.Fatal(status)
	}
}

func TestPermissionNamespaces(t *testing.T) {
	first, second := testProjection("data"), testProjection("archive")
	desired, err := project([]projection{first, first}, []projection{first, second})
	if err != nil {
		t.Fatal(err)
	}
	if len(desired) != 2 || len(desired["data"]) != 1 || desired["data"][testPair(t, first).role.Name].retire {
		t.Fatal("duplicate permission or withdrawing a still-authorized pair")
	}
	retired := desired["archive"][testPair(t, second).role.Name]
	if !retired.retire || retired.binding.Namespace != "archive" || retired.binding.Subjects[0].Namespace != "inventory" {
		t.Fatal("wrong withdrawal or service account namespace")
	}
}

func TestConflictingPair(t *testing.T) {
	first, second := testProjection("data"), testProjection("data")
	second.account.Name = "another"
	if _, err := project([]projection{first}, []projection{second}); err == nil {
		t.Fatal("accepted conflicting bindings")
	}
}

func TestIndependentNamespaces(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	api := fake.NewSimpleDynamicClient(scheme)
	env := environment{api: api}
	desired, err := project([]projection{testProjection("data"), testProjection("archive")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, namespace := range []string{"data", "archive"} {
		for _, want := range desired[namespace] {
			d, status := observed{}.compare(want)
			if status.State != base.Pending {
				t.Fatal(status)
			}
			if err := env.apply(t.Context(), d); err != nil {
				t.Fatal(err)
			}
			got, err := api.Resource(v1.SchemeGroupVersion.WithResource("roles")).Namespace(namespace).Get(t.Context(), d.Name, metav1.GetOptions{})
			if err != nil || got.GetNamespace() != namespace {
				t.Fatalf("missing role in %s: %v", namespace, err)
			}
		}
	}
	for _, action := range api.Actions() {
		if action.GetNamespace() != "data" && action.GetNamespace() != "archive" {
			t.Fatal("unexpected namespace", action.GetNamespace())
		}
	}
}

func TestEnvironmentRequired(t *testing.T) {
	if _, err := (Reconciler{}).Reconcile(t.Context()); err == nil {
		t.Fatal("accepted missing Resources environment")
	}
}

// A fresh read must confirm a committed write even when the response was lost.
func TestLostResponse(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	p := testPair(t, testProjection("data"))
	d, _ := observed{}.compare(intent{pair: p})
	role := p.role.DeepCopy()
	role.UID, role.ResourceVersion = "role", "1"
	env := environment{api: fake.NewSimpleDynamicClient(scheme, role)}
	status, err := env.verify(t.Context(), d, io.ErrUnexpectedEOF)
	if err != nil || status.State != base.Pending {
		t.Fatalf("unconfirmed write: %v %v", status, err)
	}
}
