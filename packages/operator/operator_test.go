package operator

import (
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/dynamic/fake"

	"github.com/theking90000/chomage/base"
)

func TestPublicationAndSelfUpdate(t *testing.T) {
	ctx := t.Context()
	source := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "operator.chomage.dev/v1", "kind": "Operator",
		"metadata": map[string]any{"name": "default", "uid": "local", "resourceVersion": "42"},
		"spec":     map[string]any{"image": "example.org/chomage:v1", "identity": "cluster-key"},
	}}
	inventory := fake.NewSimpleDynamicClient(runtime.NewScheme(), source)
	crd, err := definitions.ReadFile("crds/operators.yaml")
	if err != nil {
		t.Fatal(err)
	}
	def := &unstructured.Unstructured{}
	if err := yaml.Unmarshal(crd, &def.Object); err != nil {
		t.Fatal(err)
	}
	def.Object["status"] = map[string]any{"conditions": []any{map[string]any{"type": "Established", "status": "True"}}}
	cluster := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{operators: "OperatorList"}, def)
	run := func() {
		t.Helper()
		for range 8 {
			d, err := current(ctx, inventory)
			if err != nil || d == nil {
				t.Fatalf("current: %v", err)
			}
			got, err := d.install(ctx, cluster)
			if err != nil {
				t.Fatal(err)
			}
			if got.State == base.Unknown || got.State == base.Converged {
				return
			}
			if got.State != base.Pending {
				t.Fatalf("unexpected result %+v", got)
			}
		}
		t.Fatal("installation never settled")
	}
	run()
	remote, err := cluster.Resource(operators).Get(ctx, "default", metav1.GetOptions{})
	if err != nil || remote.GetUID() != "" || remote.GetResourceVersion() != "" {
		t.Fatalf("publication: %v, %v", remote, err)
	}
	// A later workstation pass must update an existing remote declaration.
	source.Object["spec"].(map[string]any)["image"] = "example.org/chomage:v1.1"
	if _, err := inventory.Resource(operators).Update(ctx, source, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	run()
	remote, err = cluster.Resource(operators).Get(ctx, "default", metav1.GetOptions{})
	if err != nil || remote.Object["spec"].(map[string]any)["image"] != "example.org/chomage:v1.1" {
		t.Fatalf("existing declaration was not updated: %v", err)
	}
	deployments := cluster.Resource(schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}).Namespace(namespace)
	deployment, err := deployments.Get(ctx, "chomage", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	volumes, _, _ := unstructured.NestedSlice(deployment.Object, "spec", "template", "spec", "volumes")
	if len(volumes) != 1 {
		t.Fatal("missing identity mount")
	}
	optional, _, err := unstructured.NestedBool(volumes[0].(map[string]any), "secret", "optional")
	if err != nil || !optional {
		t.Fatal("missing identity Secret would prevent Pod startup")
	}
	tolerations, _, _ := unstructured.NestedSlice(deployment.Object, "spec", "template", "spec", "tolerations")
	if len(tolerations) != 1 || tolerations[0].(map[string]any)["key"] != "node-role.kubernetes.io/control-plane" ||
		tolerations[0].(map[string]any)["effect"] != "NoSchedule" {
		t.Fatal("expected only the control-plane NoSchedule toleration")
	}
	// Flux changes the in-cluster declaration. The operator reads that same API.
	inventory = cluster
	remote.Object["spec"] = map[string]any{"image": "example.org/chomage:v2"}
	if _, err := cluster.Resource(operators).Update(ctx, remote, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	run()
	deployment, err = deployments.Get(ctx, "chomage", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	containers, _, _ := unstructured.NestedSlice(deployment.Object, "spec", "template", "spec", "containers")
	if containers[0].(map[string]any)["image"] != "example.org/chomage:v2" {
		t.Fatal("image not updated")
	}
	if _, found, _ := unstructured.NestedSlice(deployment.Object, "spec", "template", "spec", "volumes"); found {
		t.Fatal("identity still mounted")
	}
	deployment.SetGeneration(2)
	deployment.Object["status"] = map[string]any{"observedGeneration": int64(2), "replicas": int64(1), "availableReplicas": int64(1), "updatedReplicas": int64(1)}
	if _, err := deployments.UpdateStatus(ctx, deployment, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	cluster.ClearActions()
	d, err := current(ctx, cluster)
	if err != nil {
		t.Fatal(err)
	}
	if r, err := d.install(ctx, cluster); err != nil || r.State != base.Converged {
		t.Fatalf("%+v %v", r, err)
	}
	for _, a := range cluster.Actions() {
		if a.GetVerb() != "get" && a.GetVerb() != "list" {
			t.Fatalf("unexpected write: %v", a)
		}
	}
}
