package operator

import (
	"context"
	"encoding/base64"
	"fmt"
	"reflect"

	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/credentials"
)

func (d *declaration) ensure(ctx context.Context, client dynamic.Interface, want *unstructured.Unstructured) (base.Result, error) {
	// All kinds in the embedded resources have regular plurals.
	gvr, _ := meta.UnsafeGuessKindToResource(want.GroupVersionKind())
	api := client.Resource(gvr).Namespace(want.GetNamespace())
	target := want.GetKind() + "/" + want.GetName()
	live, err := api.Get(ctx, want.GetName(), metav1.GetOptions{})
	missing := apierrors.IsNotFound(err) && !apierrors.IsUnexpectedServerError(err)
	if err != nil && !missing {
		return failure(ctx, "get "+target, err)
	}
	isDefinition := want.GetKind() == "CustomResourceDefinition"
	if !isDefinition && want.GetKind() != "Namespace" {
		want.SetAnnotations(map[string]string{owner: d.object.GetName()})
	}
	if !missing {
		if live.GetDeletionTimestamp() != nil {
			return base.Result{State: base.Blocked, Message: target + " is terminating"}, nil
		}
		switch want.GetKind() {
		case "Namespace":
			return base.Result{State: base.Converged}, nil
		case "CustomResourceDefinition":
			if live.GetLabels()["app.kubernetes.io/managed-by"] != manager {
				return base.Result{State: base.Blocked, Message: target + " is unmanaged"}, nil
			}
		case "Operator":
			// A declaration already present in the shared inventory needs no adoption.
			if reflect.DeepEqual(want.Object["spec"], live.Object["spec"]) {
				return base.Result{State: base.Converged}, nil
			}
			fallthrough
		default:
			if live.GetAnnotations()[owner] != d.object.GetName() {
				return base.Result{State: base.Blocked, Message: target + " is unmanaged"}, nil
			}
		}
		if matches(want, live) {
			return ready(live), nil
		}
	}

	if want.GetKind() == "Secret" {
		key, err := credentials.Resolve(ctx, credentials.Ref{Name: d.identity})
		if err != nil {
			return base.Result{}, err
		}
		defer clear(key)
		if base64.StdEncoding.EncodeToString(key) != want.Object["data"].(map[string]any)[d.identity] {
			return base.Result{State: base.Unknown, Message: "operator identity changed during reconciliation"}, nil
		}
	}
	fresh, err := current(ctx, d.inventory)
	if err != nil {
		return base.Result{}, err
	}
	if fresh == nil || fresh.object.GetUID() != d.object.GetUID() || fresh.object.GetResourceVersion() != d.object.GetResourceVersion() {
		return base.Result{State: base.Unknown, Message: "Operator changed during reconciliation"}, nil
	}
	switch {
	case isDefinition:
		// Share the inventory publisher's field manager when both APIs coincide.
		want.SetResourceVersion("0")
		if !missing {
			want.SetResourceVersion(live.GetResourceVersion())
		}
		_, err = api.Apply(ctx, want.GetName(), want, metav1.ApplyOptions{FieldManager: "chomage-definitions"})
	case missing:
		_, err = api.Create(ctx, want, metav1.CreateOptions{})
	default:
		// Keep server metadata and guard the update with the observed resource version.
		for _, field := range []string{"spec", "data", "roleRef", "subjects"} {
			if value, ok := want.Object[field]; ok {
				live.Object[field] = value
			}
		}
		_, err = api.Update(ctx, live, metav1.UpdateOptions{})
	}
	if err != nil {
		return failure(ctx, "write "+target, err)
	}
	return base.Result{State: base.Pending, Message: "published " + target}, nil
}

func matches(want, live *unstructured.Unstructured) bool {
	switch want.GetKind() {
	case "Deployment":
		// Include server defaults in the comparison only where declared. Removing
		// the identity must also remove its volume.
		volumes, _, _ := unstructured.NestedSlice(live.Object, "spec", "template", "spec", "volumes")
		desired, _, _ := unstructured.NestedSlice(want.Object, "spec", "template", "spec", "volumes")
		return len(volumes) == len(desired) && equality.Semantic.DeepDerivative(want.Object["spec"], live.Object["spec"])
	case "CustomResourceDefinition":
		return equality.Semantic.DeepDerivative(want.Object["spec"], live.Object["spec"])
	case "ClusterRoleBinding":
		return reflect.DeepEqual(want.Object["roleRef"], live.Object["roleRef"]) && reflect.DeepEqual(want.Object["subjects"], live.Object["subjects"])
	case "Secret":
		return reflect.DeepEqual(want.Object["data"], live.Object["data"])
	case "ServiceAccount":
		return true
	default:
		return false
	}
}

func ready(obj *unstructured.Unstructured) base.Result {
	switch obj.GetKind() {
	case "CustomResourceDefinition":
		conditions, _, _ := unstructured.NestedSlice(obj.Object, "status", "conditions")
		for _, c := range conditions {
			condition, _ := c.(map[string]any)
			if condition["type"] == "Established" && condition["status"] == "True" {
				return base.Result{State: base.Converged}
			}
		}
		return base.Result{State: base.Unknown, Message: "Operator CRD is not established"}
	case "Deployment":
		observed, _, _ := unstructured.NestedInt64(obj.Object, "status", "observedGeneration")
		updated, _, _ := unstructured.NestedInt64(obj.Object, "status", "updatedReplicas")
		available, _, _ := unstructured.NestedInt64(obj.Object, "status", "availableReplicas")
		total, _, _ := unstructured.NestedInt64(obj.Object, "status", "replicas")
		if observed != obj.GetGeneration() || updated != 1 || available != 1 || total != 1 {
			return base.Result{State: base.Unknown, Message: "Chomage rollout is incomplete"}
		}
	}
	return base.Result{State: base.Converged}
}

func failure(ctx context.Context, operation string, err error) (base.Result, error) {
	if ctx.Err() != nil {
		return base.Result{}, ctx.Err()
	}
	// A rejected Secret can be echoed in an API error body.
	msg := operation + ": " + string(apierrors.ReasonForError(err))
	if apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) || apierrors.IsInvalid(err) || apierrors.IsNotFound(err) {
		return base.Result{State: base.Blocked, Message: msg}, nil
	}
	return base.Result{}, fmt.Errorf("%s", msg)
}
