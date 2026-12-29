package chart

import (
	"context"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"

	"github.com/theking90000/chomage/base"
)

const registryAnnotation = "credentials.chomage.dev/dockerconfigjson"

func pullSecret(repo *unstructured.Unstructured) string {
	if field(repo, "spec", "credentialRef", "name") != "" {
		return "oci-" + string(repo.GetUID())
	}
	return field(repo, "spec", "secretRef", "name")
}

// The repository owns the request. Only the Secret reconciler supplies
// credential bytes. Flux reads the same Secret for every chart in this repo.
func registryAuth(ctx context.Context, client dynamic.Interface, repo *unstructured.Unstructured) (base.Result, error) {
	api := client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "secrets"}).Namespace(namespace)
	name := "oci-" + string(repo.GetUID())
	ref := field(repo, "spec", "credentialRef", "name")
	obj, err := api.Get(ctx, name, metav1.GetOptions{})
	switch {
	case apierrors.IsNotFound(err):
		if ref == "" {
			return base.Result{State: base.Converged}, nil
		}
		// Kubernetes validates the required JSON key even before the first fill.
		want := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "v1", "kind": "Secret", "type": "kubernetes.io/dockerconfigjson",
			"data": map[string]any{".dockerconfigjson": "e30="}, // {}
		}}
		want.SetName(name)
		want.SetNamespace(namespace)
		want.SetOwnerReferences([]metav1.OwnerReference{*metav1.NewControllerRef(repo, group.WithKind("Repository"))})
		want.SetAnnotations(map[string]string{registryAnnotation: ref})
		_, err = api.Create(ctx, want, metav1.CreateOptions{})
	case err != nil:
		return base.Result{}, fmt.Errorf("read registry Secret %s: %s", name, apierrors.ReasonForError(err))
	case !metav1.IsControlledBy(obj, repo):
		if ref == "" {
			return base.Result{State: base.Converged}, nil
		}
		return base.Result{State: base.Blocked, Message: "unmanaged registry Secret " + name}, nil
	case obj.GetDeletionTimestamp() != nil:
		return waiting("registry Secret " + name + " is terminating"), nil
	case ref == "" || obj.GetAnnotations()[registryAnnotation] != ref || field(obj, "type") != "kubernetes.io/dockerconfigjson":
		// Never carry the previous credential into a different request.
		uid, rv := obj.GetUID(), obj.GetResourceVersion()
		err = api.Delete(ctx, name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &rv}})
	default:
		return base.Result{State: base.Converged}, nil
	}
	if apierrors.IsConflict(err) || apierrors.IsAlreadyExists(err) || apierrors.IsNotFound(err) {
		return waiting("registry Secret " + name + " changed"), nil
	}
	if err != nil {
		return base.Result{}, fmt.Errorf("write registry Secret %s: %s", name, apierrors.ReasonForError(err))
	}
	return base.Result{State: base.Pending}, nil
}
