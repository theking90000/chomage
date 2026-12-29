package publish

import (
	"context"
	"errors"
	"reflect"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"

	"github.com/theking90000/chomage/base"
)

type targetKey struct{}

// WithTarget shares the caller's Kubernetes client with dependent publishers.
func WithTarget(ctx context.Context, target dynamic.Interface) context.Context {
	return context.WithValue(ctx, targetKey{}, target)
}

// Spec publishes one cluster-scoped declaration without transferring inventory
// metadata or adopting objects managed by another writer.
func Spec(ctx context.Context, gvr schema.GroupVersionResource, obj *unstructured.Unstructured) (base.Result, error) {
	target, ok := ctx.Value(targetKey{}).(dynamic.Interface)
	if !ok {
		return base.Result{}, errors.New("missing Kubernetes publication target")
	}
	api := target.Resource(gvr)
	name := obj.GetName()
	label := obj.GetKind() + "/" + name
	managed := gvr.Group + "/published"
	live, err := api.Get(ctx, name, metav1.GetOptions{})
	operation := "get "
	switch {
	case apierrors.IsNotFound(err):
		// GET also returns 404 for an absent object. A collection POST
		// distinguishes that case from an API that isn't served yet.
		want := &unstructured.Unstructured{Object: map[string]any{"spec": obj.Object["spec"]}}
		want.SetGroupVersionKind(obj.GroupVersionKind())
		want.SetName(name)
		want.SetAnnotations(map[string]string{managed: "true"})
		operation = "create "
		_, err = api.Create(ctx, want, metav1.CreateOptions{})
	case err != nil:
		return Failure(ctx, operation+label, err)
	case live.GetDeletionTimestamp() != nil:
		return base.Result{State: base.Unknown, Message: label + " is terminating"}, nil
	case reflect.DeepEqual(live.Object["spec"], obj.Object["spec"]):
		return base.Result{State: base.Converged}, nil
	case live.GetAnnotations()[managed] != "true":
		return base.Result{State: base.Blocked, Message: label + " is managed outside this publisher"}, nil
	default:
		operation = "update "
		live.Object["spec"] = obj.Object["spec"]
		_, err = api.Update(ctx, live, metav1.UpdateOptions{})
	}
	if apierrors.IsNotFound(err) {
		return base.Result{State: base.Unknown, Message: "waiting for Kubernetes to serve " + gvr.Resource + "." + gvr.Group}, nil
	}
	if err != nil {
		return Failure(ctx, operation+label, err)
	}
	return base.Result{State: base.Pending}, nil
}

// Failure omits API response bodies, which may contain credential data.
func Failure(ctx context.Context, operation string, err error) (base.Result, error) {
	if ctx.Err() != nil {
		return base.Result{}, ctx.Err()
	}
	state := base.Unknown
	if apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) || apierrors.IsInvalid(err) || apierrors.IsBadRequest(err) {
		state = base.Blocked
	}
	return base.Result{State: state, Message: operation + ": " + string(apierrors.ReasonForError(err))}, nil
}
