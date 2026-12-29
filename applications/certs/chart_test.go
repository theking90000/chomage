package main

import (
	"bytes"
	"io"
	"os/exec"
	"testing"

	"github.com/theking90000/chomage/base"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/dynamic/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestPackageBootstrap(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("Helm is unavailable")
	}
	data, err := exec.Command("helm", "template", "certs", "chart", "--namespace", "chomage-system", "--set", "image=certs:test,email=admin@example.org").CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, data)
	}
	decoder := yaml.NewYAMLOrJSONDecoder(bytes.NewReader(data), 4096)
	objects := map[string]*u.Unstructured{}
	for {
		obj := &u.Unstructured{}
		if err := decoder.Decode(obj); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		switch obj.GetKind() {
		case "HelmRelease", "OCIRepository", "Issuer", "ClusterIssuer", "Certificate":
			t.Fatalf("unexpected install-time resource %s", obj.GetKind())
		}
		objects[obj.GetKind()+"/"+obj.GetName()] = obj
	}
	for _, key := range []string{"Deployment/cert-manager", "Deployment/cert-manager-webhook", "Deployment/cert-manager-cainjector", "CustomResourceDefinition/certificates.cert-manager.io", "CustomResourceDefinition/certificates.certs.chomage.dev", "Deployment/chomage-certs-controller", "Deployment/chomage-certs-solver", "APIService/v1alpha1.acme.chomage.dev"} {
		if objects[key] == nil {
			t.Fatal("missing", key)
		}
	}
	controller := objects["Deployment/chomage-certs-controller"]
	containers, _, _ := u.NestedSlice(controller.Object, "spec", "template", "spec", "containers")
	env, _, _ := u.NestedSlice(containers[0].(map[string]any), "env")
	owner := objects["APIService/v1alpha1.acme.chomage.dev"]
	owner.SetUID("solver")
	client := fake.NewSimpleDynamicClient(runtime.NewScheme(), owner)
	group, err := bootstrap(client, env[0].(map[string]any)["value"].(string))
	if err != nil || len(group) != 5 {
		t.Fatal(len(group), err)
	}
	unavailable := true
	client.PrependReactor("create", "clusterissuers", func(ktesting.Action) (bool, runtime.Object, error) {
		if unavailable {
			return true, nil, apierrors.NewServiceUnavailable("webhook unavailable")
		}
		return false, nil, nil
	})
	ctx := t.Context()
	if _, err := group.Reconcile(ctx); err == nil {
		t.Fatal("lost admission error")
	}
	unavailable = false
	if res, err := group.Reconcile(ctx); err != nil || res.State != base.Pending {
		t.Fatal(res, err)
	}
	api := client.Resource(managed.GroupVersion().WithResource("clusterissuers"))
	read := func() *u.Unstructured {
		t.Helper()
		obj, err := api.Get(ctx, "chomage-certs", metav1.GetOptions{})
		if err != nil || !metav1.IsControlledBy(obj, owner) || field(obj, "spec", "acme", "email") != "admin@example.org" {
			t.Fatal(obj, err)
		}
		return obj
	}
	obj := read()
	obj.Object["spec"] = map[string]any{}
	if _, err := api.Update(ctx, obj, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if res, err := group.Reconcile(ctx); err != nil || res.State != base.Pending {
		t.Fatal(res, err)
	}
	obj = read()
	client.ClearActions()
	if res, err := group.Reconcile(ctx); err != nil || res.State != base.Converged {
		t.Fatal(res, err)
	}
	for _, a := range client.Actions() {
		if a.GetVerb() != "get" {
			t.Fatal(a)
		}
	}
	obj.SetOwnerReferences(nil)
	if _, err := api.Update(ctx, obj, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if res, err := group.Reconcile(ctx); err != nil || res.State != base.Blocked {
		t.Fatal(res, err)
	}
}
