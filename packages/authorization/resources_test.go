package authorization

import (
	"context"
	"testing"

	"github.com/theking90000/chomage/base"
	apiext "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	v1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/validation"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/dynamic/fake"
)

func TestDefinitions(t *testing.T) {
	files, err := definitions.ReadDir("crds")
	if err != nil || len(files) != 3 {
		t.Fatal("missing definitions")
	}
	for _, f := range files {
		data, err := definitions.ReadFile("crds/" + f.Name())
		var def v1.CustomResourceDefinition
		if err != nil || yaml.UnmarshalStrict(data, &def) != nil {
			t.Fatal(f.Name())
		}
		v1.SetDefaults_CustomResourceDefinition(&def)
		var internal apiext.CustomResourceDefinition
		if err = v1.Convert_v1_CustomResourceDefinition_To_apiextensions_CustomResourceDefinition(&def, &internal, nil); err != nil {
			t.Fatal(err)
		}
		if errs := validation.ValidateCustomResourceDefinition(t.Context(), &internal); len(errs) > 0 {
			t.Fatal(f.Name(), errs)
		}
	}
}

func TestProtectedCollection(t *testing.T) {
	ns := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "Namespace"}}
	ns.SetName("evidence")
	ns.SetUID("generation")
	e := tree(t)
	spec, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&e.Children[0].Child)
	if err != nil {
		t.Fatal(err)
	}
	obj := &unstructured.Unstructured{Object: map[string]any{"apiVersion": apiVersion, "kind": "Grant", "spec": spec}}
	obj.SetName("grant")
	obj.SetUID("object")
	obj.SetNamespace("evidence")
	obj.SetResourceVersion("2")
	api := fake.NewSimpleDynamicClient(runtime.NewScheme(), ns, obj)
	p := GrantPublication{Collection: Collection{api, "home", "first", "evidence", "generation"}, Name: "grant", Child: e.Children[0].Child, Evidence: func(context.Context) (Evidence, error) { return e, nil }}
	got, err := p.Reconcile(t.Context())
	if err != nil || got.State != base.Converged {
		t.Fatal(got, err)
	}
	for _, action := range api.Actions() {
		if action.GetVerb() != "get" {
			t.Fatal("unexpected write")
		}
	}
	p.UID = "wrong"
	if _, err = p.Reconcile(t.Context()); err == nil {
		t.Fatal("accepted replaced collection")
	}
}

func TestInterruptedFact(t *testing.T) {
	ns := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "Namespace"}}
	ns.SetName("evidence")
	ns.SetUID("generation")
	obs := tree(t).Facts[4]
	spec, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&obs.Relationship)
	if err != nil {
		t.Fatal(err)
	}
	obj := &unstructured.Unstructured{Object: map[string]any{"apiVersion": apiVersion, "kind": "Relationship", "spec": spec}}
	obj.SetName("assignment")
	obj.SetUID("object")
	obj.SetNamespace("evidence")
	obj.SetResourceVersion("2")
	api := fake.NewSimpleDynamicClient(runtime.NewScheme(), ns, obj)
	p := FactPublication{
		Collection: Collection{api, "home", obs.By, "evidence", "generation"}, Name: "assignment", Relationship: obs.Relationship,
		Observe: func(context.Context) (Status, Window, error) { return obs.Status, clock, nil },
	}
	for i, want := range []base.State{base.Pending, base.Converged} {
		got, err := p.Reconcile(t.Context())
		if err != nil || got.State != want {
			t.Fatal(i, got, err)
		}
	}
	n := 0
	for _, a := range api.Actions() {
		if a.GetVerb() == "update" && a.GetSubresource() == "status" {
			n++
		}
	}
	if n != 1 {
		t.Fatal("expected one status write")
	}
}
