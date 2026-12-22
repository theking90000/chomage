package main

import (
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/editor/api"
	"github.com/theking90000/chomage/configuration/intent"
	fluxsource "github.com/theking90000/chomage/integrations/flux/source"
	"github.com/theking90000/chomage/integrations/kubernetes/controller"
)

func TestObservePermission(t *testing.T) {
	const testApplicationUID = "11223344-5566-7788-9900-aabbccddeeff"
	ctx := t.Context()
	p := editorapi.Permission{Application: "console", Rules: []editorapi.PermissionRule{{
		APIGroups: []string{intent.CoreGroup}, Resources: []string{"*"}, Verbs: []string{"get"},
	}, {
		APIGroups: []string{"http.example.org"}, Resources: []string{"httpmessages"}, Verbs: []string{"get"}, ResourceNames: []string{"welcome"},
	}}}
	spec, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&p)
	if err != nil {
		t.Fatal(err)
	}
	obj, app := controller.Resource("Permission"), controller.Resource("Application")
	for _, item := range []*unstructured.Unstructured{obj, app} {
		item.SetNamespace("apps")
	}
	obj.SetName("read")
	obj.SetGeneration(1)
	obj.Object["spec"] = spec
	app.SetName(p.Application)
	app.SetUID(testApplicationUID)
	api := fake.NewClientBuilder().WithStatusSubresource(obj).WithObjects(obj, app).Build()
	c := permissionController{Client: api, live: api}
	key := client.ObjectKeyFromObject(obj)
	check := func(reason string) {
		t.Helper()
		if result, err := c.Reconcile(ctx, ctrl.Request{NamespacedName: key}); err != nil || result.RequeueAfter == 0 {
			t.Fatal(result, err)
		}
		if err := api.Get(ctx, key, obj); err != nil {
			t.Fatal(err)
		}
		conditions, _, _ := unstructured.NestedSlice(obj.Object, "status", "conditions")
		if len(conditions) != 1 || conditions[0].(fields)["reason"] != reason || conditions[0].(fields)["message"] == "" {
			t.Fatalf("want %s, got %v", reason, conditions)
		}
	}
	check("IsolationRequired")
	app.Object["spec"] = fields{"namespace": coreapi.IsolatedNamespace}
	if err := api.Update(ctx, app); err != nil {
		t.Fatal(err)
	}
	check("BootstrapRequired")
	role, binding := fluxsource.PermissionGrant(coreapi.DefaultSync, obj.GetName(), p, testApplicationUID)
	if rule := role.Rules[1]; len(rule.Resources) != 2 || rule.Resources[0] != "httpmessages.http.example.org" ||
		rule.Resources[1] != editorapi.GitCatalog || len(rule.ResourceNames) != 1 || rule.ResourceNames[0] != "welcome" {
		t.Fatal("incorrect external grant", rule)
	}
	for _, name := range role.Rules[0].Resources {
		if strings.ContainsAny(name, "*/") {
			t.Fatal("base resource grant includes a wildcard or subresource")
		}
	}
	for _, grant := range []client.Object{&role, &binding} {
		grant.SetUID("bootstrap-grant")
		grant.SetLabels(map[string]string{"chomage.dev/owner": "bootstrap", "chomage.dev/instance": "9d1c26df-b04f-4e16-adf5-5bcfaf045d1f"})
		if err := api.Create(ctx, grant); err != nil {
			t.Fatal(err)
		}
	}
	check("GrantReady")
	version := obj.GetResourceVersion()
	check("GrantReady")
	if obj.GetResourceVersion() != version {
		t.Fatal("unchanged status was rewritten")
	}
	binding.Subjects[0].Name = coreapi.ApplicationAccount("30384f4d-bd1f-46a9-9b06-128ec2fae63d")
	if err := api.Update(ctx, &binding); err != nil {
		t.Fatal(err)
	}
	check("GrantDrift")
	binding.SetLabels(nil)
	if err := api.Update(ctx, &binding); err != nil {
		t.Fatal(err)
	}
	check("OwnershipConflict")
}
