package flux

import (
	"slices"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"

	"github.com/theking90000/chomage/base"
)

func TestOperatorHandoff(t *testing.T) {
	ctx := t.Context()
	client := fake.NewSimpleDynamicClient(runtime.NewScheme())
	pass := func(want base.State) {
		t.Helper()
		client.ClearActions()
		result, err := reconcile(ctx, client)
		if err != nil || result.State != want {
			t.Fatalf("want state %v, got %+v, %v", want, result, err)
		}
		if want != base.Pending {
			for _, action := range client.Actions() {
				if action.GetVerb() != "get" {
					t.Fatalf("unexpected %s on %s", action.GetVerb(), action.GetResource())
				}
			}
		}
	}

	pass(base.Pending)
	deployments := client.Resource(schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}).Namespace(namespace)
	deployment, err := deployments.Get(ctx, operator, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// A later chart version is Helm's responsibility.
	deployment.SetGeneration(2)
	deployment.Object["status"] = map[string]any{"observedGeneration": int64(2), "availableReplicas": int64(1)}
	labels := deployment.GetLabels()
	labels["helm.sh/chart"] = "flux-operator-1.0.0"
	deployment.SetLabels(labels)
	if _, err := deployments.Update(ctx, deployment, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	pass(base.Pending)
	pass(base.Converged)

	instances := client.Resource(schema.GroupVersionResource{Group: "fluxcd.controlplane.io", Version: "v1", Resource: "fluxinstances"}).Namespace(namespace)
	instance, err := instances.Get(ctx, "flux", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	spec := instance.Object["spec"].(map[string]any)
	if _, ok := spec["sync"]; ok {
		t.Fatal("unexpected repository sync")
	}
	if !slices.Contains(spec["components"].([]any), any("notification-controller")) {
		t.Fatal("missing webhook receiver controller")
	}
	spec["components"] = []any{"source-controller"}
	if _, err := instances.Update(ctx, instance, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	pass(base.Pending)
	pass(base.Converged)

	releases := client.Resource(schema.GroupVersionResource{Group: "helm.toolkit.fluxcd.io", Version: "v2", Resource: "helmreleases"}).Namespace(namespace)
	hr, err := releases.Get(ctx, operator, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	hr.Object["spec"].(map[string]any)["releaseName"] = "wrong"
	if _, err := releases.Update(ctx, hr, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	pass(base.Pending)
	pass(base.Converged)

	hr.SetLabels(nil)
	if _, err := releases.Update(ctx, hr, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	pass(base.Blocked)
}
