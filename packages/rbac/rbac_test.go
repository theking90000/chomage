package rbac

import (
	"io"
	"reflect"
	"slices"
	"testing"

	v1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic/fake"

	"github.com/theking90000/chomage/base"
)

func testPair(namespace string) pair {
	rule := policyRule("list", "reports.example", "reports", "", "")
	return newPair(namespace, "inventory", "inventory-reader", rule, []byte("assignment-"+namespace))
}

func TestNativePair(t *testing.T) {
	p := testPair("data")
	if p.role.Name == "" || p.role.Name != p.binding.Name || p.role.Namespace != "data" || p.binding.Namespace != "data" {
		t.Fatal("inconsistent RBAC pair")
	}
	rule := v1.PolicyRule{Verbs: []string{"list"}, APIGroups: []string{"reports.example"}, Resources: []string{"reports"}}
	subject := v1.Subject{Kind: "ServiceAccount", Namespace: "inventory", Name: "inventory-reader"}
	if !reflect.DeepEqual(p.role.Rules, []v1.PolicyRule{rule}) || !slices.Equal(p.binding.Subjects, []v1.Subject{subject}) ||
		p.binding.RoleRef != (v1.RoleRef{APIGroup: v1.GroupName, Kind: "Role", Name: p.role.Name}) {
		t.Fatal("broadened projection")
	}
	status := policyRule("patch", "reports.example", "reports", "status", "only")
	if !slices.Equal(status.Resources, []string{"reports/status"}) || !slices.Equal(status.ResourceNames, []string{"only"}) {
		t.Fatal("wrong restriction")
	}
	other := newPair("data", "inventory", "inventory-reader", rule, []byte("replacement"))
	if other.role.Name == p.role.Name || other.binding.RoleRef.Name == p.role.Name {
		t.Fatal("reused role")
	}
}

func TestLifecycle(t *testing.T) {
	p := testPair("data")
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
	first, second := testPair("data"), testPair("archive")
	desired, err := project([]pair{first, first}, []pair{first, second})
	if err != nil {
		t.Fatal(err)
	}
	if len(desired) != 2 || len(desired["data"]) != 1 || desired["data"][first.role.Name].retire {
		t.Fatal("duplicate permission or withdrawing a still-authorized pair")
	}
	retired := desired["archive"][second.role.Name]
	if !retired.retire || retired.binding.Namespace != "archive" || retired.binding.Subjects[0].Namespace != "inventory" {
		t.Fatal("wrong withdrawal or service account namespace")
	}
}

func TestConflictingPair(t *testing.T) {
	first, second := testPair("data"), testPair("data")
	second.binding.Subjects[0].Name = "another"
	if _, err := project([]pair{first}, []pair{second}); err == nil {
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
	desired, err := project([]pair{testPair("data"), testPair("archive")}, nil)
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
	p := testPair("data")
	d, _ := observed{}.compare(intent{pair: p})
	role := p.role.DeepCopy()
	role.UID, role.ResourceVersion = "role", "1"
	env := environment{api: fake.NewSimpleDynamicClient(scheme, role)}
	status, err := env.verify(t.Context(), d, io.ErrUnexpectedEOF)
	if err != nil || status.State != base.Pending {
		t.Fatalf("unconfirmed write: %v %v", status, err)
	}
}
