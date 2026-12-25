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
		Capability: authorization.Capability{
			Action: capabilities.ActionPrefix + capabilities.List,
			Target: map[string]string{"resource": "reports.reports.example", "namespace": namespace},
		},
		Scope:      capabilities.Namespaced,
		Account:    types.NamespacedName{Namespace: "inventory", Name: "inventory-reader"},
		Assignment: []byte("assignment-" + namespace),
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
	patch.Capability.Action = capabilities.ActionPrefix + capabilities.Patch
	patch.Capability.Target["subresource"] = "status"
	patch.Capability.Target["name"] = "only"
	status := testPair(t, patch).role.Rules[0]
	if !slices.Equal(status.Resources, []string{"reports/status"}) || !slices.Equal(status.ResourceNames, []string{"only"}) {
		t.Fatal("wrong restriction")
	}
	replacement := testProjection("data")
	replacement.Assignment = []byte("replacement")
	other := testPair(t, replacement)
	if other.role.Name == p.role.Name || other.binding.RoleRef.Name == p.role.Name {
		t.Fatal("reused role")
	}
}

func TestCoreResource(t *testing.T) {
	input := testProjection("production")
	input.Capability.Action = capabilities.ActionPrefix + capabilities.Get
	input.Capability.Target["resource"] = "pods"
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
		{"unknown field", func(p *projection) { p.Capability.Target["cluster"] = "primary" }},
		{"invalid name restriction", func(p *projection) { p.Capability.Target["name"] = "only" }},
		{"all namespaces", func(p *projection) { delete(p.Capability.Target, "namespace") }},
		{"cluster scoped", func(p *projection) {
			p.Scope = capabilities.ClusterScoped
			p.Capability.Target = map[string]string{"resource": "nodes"}
		}},
		{"missing assignment", func(p *projection) { p.Assignment = nil }},
	} {
		t.Run(test.name, func(t *testing.T) {
			input := testProjection("data")
			test.edit(&input)
			if _, err := project([]projection{input}); err == nil {
				t.Fatal("accepted authorization")
			}
		})
	}
}

func TestLifecycle(t *testing.T) {
	p := testPair(t, testProjection("data"))
	live := observed{}
	key := p.key()
	want := inventory{key: p}
	step := func(verb, resource string) difference {
		t.Helper()
		d, status := want.compare(key, live)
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
	if _, status := want.compare(key, live); status.State != base.Converged {
		t.Fatal(status)
	}
	delete(want, key)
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
	if _, status := want.compare(key, live); status.State != base.Converged {
		t.Fatal(status)
	}
}

func TestInventoryAcrossNamespaces(t *testing.T) {
	first, second := testProjection("data"), testProjection("archive")
	desired, err := project([]projection{first, first, second})
	if err != nil || len(desired) != 2 {
		t.Fatalf("expected two distinct pairs, got %d: %v", len(desired), err)
	}
	scheme := runtime.NewScheme()
	if err := v1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	api := fake.NewSimpleDynamicClient(scheme)
	env := environment{api: api}
	for key := range desired {
		d, status := desired.compare(key, observed{})
		if status.State != base.Pending || d.expected.binding.Subjects[0].Namespace != "inventory" {
			t.Fatal(status)
		}
		if err := env.apply(t.Context(), d); err != nil {
			t.Fatal(err)
		}
		got, err := env.objects(key.Namespace, "roles").Get(t.Context(), key.Name, metav1.GetOptions{})
		if err != nil || got.GetNamespace() != key.Namespace {
			t.Fatalf("missing role in %s: %v", key.Namespace, err)
		}
	}
}

func TestLastPermissionGone(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	p := testPair(t, testProjection("archive"))
	p.role.UID, p.role.ResourceVersion = "role", "1"
	p.binding.UID, p.binding.ResourceVersion = "binding", "2"
	unrelated := &v1.Role{ObjectMeta: metav1.ObjectMeta{Name: "other", Namespace: "archive", UID: "other", ResourceVersion: "3"}}
	api := fake.NewSimpleDynamicClient(scheme, &p.role, &p.binding, unrelated)
	for _, resource := range []string{"rolebindings", "roles", ""} {
		// Start each pass without any previous inventory or plan.
		env := environment{api: api}
		desired, err := project([]projection{})
		if err != nil {
			t.Fatal(err)
		}
		live, err := env.read(t.Context(), metav1.NamespaceAll)
		if err != nil {
			t.Fatal(err)
		}
		keys := desired.keys(live)
		if resource == "" {
			if len(keys) != 0 || len(live) != 1 {
				t.Fatal("expected only the unrelated object to remain")
			}
			break
		}
		if len(keys) != 1 || !keys[p.key()] {
			t.Fatalf("unexpected keys: %v", keys)
		}
		d, status := desired.compare(p.key(), live[p.key()])
		if status.State != base.Pending || d.Verb != "delete" || d.Resource != resource {
			t.Fatalf("expected deletion of %s: %+v", resource, status)
		}
		if err := env.apply(t.Context(), d); err != nil {
			t.Fatal(err)
		}
		status, err = env.verify(t.Context(), d, nil)
		if err != nil || status.State != base.Pending {
			t.Fatalf("unverified deletion: %v %v", status, err)
		}
	}
}

func TestPreserveUncertainAccess(t *testing.T) {
	p := testPair(t, testProjection("data"))
	live := observed{role: &p.role, binding: &p.binding}
	missing, err := project(nil)
	if err == nil {
		t.Fatal("accepted missing inventory")
	}
	if _, s := missing.compare(p.key(), live); s.State != base.Unknown {
		t.Fatal(s)
	}
	for _, tc := range []struct {
		name string
		edit func(observed)
	}{
		{"label alone", func(o observed) { o.binding.Annotations = nil }},
		{"opaque descriptor", func(o observed) { o.binding.Annotations[descriptor] = "assignment-data" }},
		{"wrong descriptor", func(o observed) { o.role.Annotations[descriptor] += " " }},
		{"unexpected rules", func(o observed) { o.role.Rules[0].Verbs = []string{"get"} }},
		{"another recipient", func(o observed) { o.binding.Subjects[0].Name = "other" }},
		{"owner reference", func(o observed) { o.role.OwnerReferences = []metav1.OwnerReference{{Name: "other"}} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := observed{role: p.role.DeepCopy(), binding: p.binding.DeepCopy()}
			tc.edit(o)
			if _, s := (inventory{}).compare(p.key(), o); s.State != base.Blocked {
				t.Fatal(s)
			}
		})
	}
}

func TestRemovalRecheckedAgainstCurrentState(t *testing.T) {
	p := testPair(t, testProjection("data"))
	p.binding.UID, p.binding.ResourceVersion = "binding", "2"
	live := observed{binding: &p.binding}
	d, status := (inventory{}).compare(p.key(), live)
	if status.State != base.Pending || d.Verb != "delete" || d.Resource != "rolebindings" {
		t.Fatal("expected cleanup of the remaining binding")
	}
	desired := inventory{p.key(): p}
	d, status = desired.compare(p.key(), live)
	if status.State != base.Pending || d.Verb != "create" || d.Resource != "roles" {
		t.Fatal("a restored permission must prevent the planned deletion")
	}
	live = observed{role: &p.role, foreignRef: true}
	if _, status = (inventory{}).compare(p.key(), live); status.State != base.Blocked {
		t.Fatal("cannot remove a role referenced by another binding")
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
	d, _ := inventory{p.key(): p}.compare(p.key(), observed{})
	role := p.role.DeepCopy()
	role.UID, role.ResourceVersion = "role", "1"
	env := environment{api: fake.NewSimpleDynamicClient(scheme, role)}
	status, err := env.verify(t.Context(), d, io.ErrUnexpectedEOF)
	if err != nil || status.State != base.Pending {
		t.Fatalf("unconfirmed write: %v %v", status, err)
	}
}
