package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os/exec"
	"reflect"
	"strings"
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
		case "Deployment":
			containers, _, _ := u.NestedSlice(obj.Object, "spec", "template", "spec", "containers")
			for _, c := range containers {
				container := c.(map[string]any)
				name := container["name"].(string)
				requests, _, _ := u.NestedStringMap(container, "resources", "requests")
				cpu, memory := "5m", "24Mi"
				if strings.HasPrefix(name, "cert-manager-") {
					cpu = "10m"
					memory = map[string]string{"cert-manager-controller": "40Mi", "cert-manager-cainjector": "32Mi", "cert-manager-webhook": "24Mi"}[name]
				}
				if requests["cpu"] != cpu || requests["memory"] != memory {
					t.Errorf("%s has unexpected requests: %v", name, requests)
				}
			}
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
	dashboard := objects["ConfigMap/chomage-certs-dashboard"]
	if dashboard == nil || dashboard.GetNamespace() != "cert-manager" || dashboard.GetLabels()["grafana.chomage.dev/dashboard"] != "true" {
		t.Fatal("missing certificate dashboard")
	}
	raw, _, err := u.NestedString(dashboard.Object, "data", "certs.json")
	if err != nil || !json.Valid([]byte(raw)) {
		t.Fatal("invalid dashboard JSON", err)
	}
	for _, want := range []string{"chomage-prometheus", "certmanager_certificate_ready_status", "certmanager_certificate_expiration_timestamp_seconds", "certmanager_certificate_renewal_timestamp_seconds", "{{exported_namespace}}"} {
		if !strings.Contains(raw, want) {
			t.Errorf("certificate dashboard missing %s", want)
		}
	}
	controller := objects["Deployment/chomage-certs-controller"]
	containers, _, _ := u.NestedSlice(controller.Object, "spec", "template", "spec", "containers")
	env, _, _ := u.NestedSlice(containers[0].(map[string]any), "env")
	want := []any{
		map[string]any{"name": "POD_NAMESPACE", "valueFrom": map[string]any{"fieldRef": map[string]any{"fieldPath": "metadata.namespace"}}},
		map[string]any{"name": "ACME_EMAIL", "value": "admin@example.org"},
		map[string]any{"name": "ACME_SERVER", "value": "https://acme-v02.api.letsencrypt.org/directory"},
	}
	if !reflect.DeepEqual(env, want) {
		t.Fatalf("unexpected controller configuration: %v", env)
	}
}

func TestBootstrap(t *testing.T) {
	owner := &u.Unstructured{}
	owner.SetGroupVersionKind(services.GroupVersion().WithKind("APIService"))
	owner.SetName("v1alpha1.acme.chomage.dev")
	owner.SetUID("solver")
	client := fake.NewSimpleDynamicClient(runtime.NewScheme(), owner)
	const server = "https://acme-staging-v02.api.letsencrypt.org/directory"
	group := bootstrap(client, "test-system", "admin@example.org", server)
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
	if field(obj, "spec", "acme", "server") != server || field(obj, "spec", "acme", "privateKeySecretRef", "name") != "chomage-certs-account-67f2750652314251" {
		t.Fatal(obj)
	}
	tls, err := client.Resource(managed).Namespace("test-system").Get(ctx, "chomage-certs-solver", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	names, _, _ := u.NestedStringSlice(tls.Object, "spec", "dnsNames")
	if len(names) != 1 || names[0] != "chomage-certs-solver.test-system.svc" {
		t.Fatal(names)
	}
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
