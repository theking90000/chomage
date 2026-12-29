package talosenrollment

import (
	"context"
	"reflect"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/packages/resources/server"
)

type observer struct{ ctx context.Context }

func (o *observer) Reconcile(ctx context.Context) (base.Result, error) {
	o.ctx = ctx
	return base.Result{State: base.Converged}, nil
}

func TestEnrollmentDefinition(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	var host server.Reconciler
	defer host.Destroy()
	var reader observer
	root := server.WithChild(t.Context(), compose.Sequential{New(), &reader})
	pass := func(want base.State) {
		t.Helper()
		if got, err := host.Reconcile(root); err != nil || got.State != want {
			t.Fatalf("want %v, got %+v: %v", want, got, err)
		}
	}
	pass(base.Pending)
	pass(base.Converged)

	// References can precede their definitions.
	ctx := reader.ctx
	api, err := resources.ClientFromContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	gvr := schema.GroupVersionResource{Group: "talos.chomage.dev", Version: "v1", Resource: "talosenrollments"}
	enrollments := api.Resource(gvr)
	network := map[string]any{"member": "beacon-backbone"}
	spec := map[string]any{"machine": "beacon", "configuration": "beacon-os", "network": network}
	obj := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": gvr.GroupVersion().String(), "kind": "TalosEnrollment",
		"metadata": map[string]any{"name": "install-beacon"}, "spec": spec,
	}}
	created, err := enrollments.Create(ctx, obj, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	pass(base.Blocked)
	got, err := enrollments.Get(ctx, obj.GetName(), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got.GetResourceVersion() != created.GetResourceVersion() || !reflect.DeepEqual(got.Object["spec"], spec) {
		t.Fatal("enrollment changed or lost references")
	}

	obj.SetName("invalid")
	delete(network, "member")
	if _, err := enrollments.Create(ctx, obj, metav1.CreateOptions{}); !apierrors.IsInvalid(err) {
		t.Fatalf("expected rejection of missing member, got %v", err)
	}
}
