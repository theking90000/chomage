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

const generated = "chomage-g-a77vobr35qmzydpyy545m64ithdg5hjhiqwrjrv37wyc45iw74va"

var target = Right{
	Capability:   Operation{actionPrefix + "list", Target{Cluster: "primary", Namespace: "data", Group: "reports.example", Resource: "reports"}},
	NamespaceUID: "ns-42", APIAssignment: "api-9", Principal: "p-7", Release: "release-a",
	AccountNamespace: "inventory", AccountName: "inventory-reader", AccountUID: "sa-1",
}

func TestCompile(t *testing.T) {
	p, ok := target.compile()
	if !ok || p.role.Name != generated || p.binding.Name != generated {
		t.Fatal("descriptor fixture failed")
	}
	rule := v1.PolicyRule{Verbs: []string{"list"}, APIGroups: []string{"reports.example"}, Resources: []string{"reports"}}
	subject := v1.Subject{Kind: "ServiceAccount", Namespace: "inventory", Name: "inventory-reader"}
	if !reflect.DeepEqual(p.role.Rules, []v1.PolicyRule{rule}) || !slices.Equal(p.binding.Subjects, []v1.Subject{subject}) ||
		p.binding.RoleRef != (v1.RoleRef{APIGroup: v1.GroupName, Kind: "Role", Name: generated}) {
		t.Fatal("broadened projection")
	}
	for _, edit := range []func(*Right){
		func(r *Right) { r.Capability.Target.Name = "filter" },
		func(r *Right) { r.Capability.Target.Group = v1.GroupName },
		func(r *Right) { r.Capability.Target.Resource = "reports/status" },
		func(r *Right) { r.Capability.Target.Resource = "*" },
		func(r *Right) { r.Capability.Target.Subresource = "status" },
		func(r *Right) { r.Capability.Action = actionPrefix + "bind" },
		func(r *Right) { r.Capability.Action = "other/list" },
	} {
		r := target
		edit(&r)
		if _, ok = r.compile(); ok {
			t.Fatal("unsupported operation")
		}
	}
	r := target
	r.Capability.Action = actionPrefix + "patch"
	r.Capability.Target.Subresource = "status"
	r.Capability.Target.Name = "only"
	status, ok := r.compile()
	if !ok || status.role.Rules[0].Resources[0] != "reports/status" || status.role.Rules[0].ResourceNames[0] != "only" {
		t.Fatal("wrong restriction")
	}
	r = target
	r.AccountUID = "replacement"
	other, _ := r.compile()
	if other.role.Name == generated || other.binding.RoleRef.Name == generated {
		t.Fatal("reused role")
	}
}

func TestLifecycle(t *testing.T) {
	p, ok := target.compile()
	if !ok {
		t.Fatal("invalid fixture")
	}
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
	second := target
	second.Capability.Target.Namespace = "archive"
	second.NamespaceUID = "ns-99"
	p, _ := second.compile()
	desired, err := project([]Right{target, target}, []Right{target, second})
	if err != nil {
		t.Fatal(err)
	}
	if len(desired) != 2 || len(desired["data"]) != 1 || desired["data"][generated].retire {
		t.Fatal("duplicate permission or withdrawing a still-authorized pair")
	}
	retired := desired["archive"][p.role.Name]
	if !retired.retire || retired.binding.Namespace != "archive" || retired.binding.Subjects[0].Namespace != "inventory" {
		t.Fatal("wrong withdrawal or service account namespace")
	}
}

func TestIndependentNamespaces(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	api := fake.NewSimpleDynamicClient(scheme)
	env := environment{api: api}
	second := target
	second.Capability.Target.Namespace = "archive"
	second.NamespaceUID = "ns-99"
	desired, err := project([]Right{target, second}, nil)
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
	p, _ := target.compile()
	d, _ := observed{}.compare(intent{pair: p})
	role := p.role.DeepCopy()
	role.UID, role.ResourceVersion = "role", "1"
	env := environment{api: fake.NewSimpleDynamicClient(scheme, role)}
	status, err := env.verify(t.Context(), d, io.ErrUnexpectedEOF)
	if err != nil || status.State != base.Pending {
		t.Fatalf("unconfirmed write: %v %v", status, err)
	}
}
