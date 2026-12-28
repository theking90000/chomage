package publish

import (
	"context"
	"errors"
	"log/slog"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/discovery/cached/memory"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/restmapper"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/resources"
)

func Apply(ctx context.Context, objects Declarations) (base.Result, error) {
	config, err := resources.KubeconfigFromContext(ctx)
	if err != nil {
		return base.Result{}, err
	}
	cfg, err := clientcmd.RESTConfigFromKubeConfig(config)
	if err != nil {
		return base.Result{}, err
	}
	dynamicConfig := *cfg
	dynamicConfig.Burst = 1_000_000
	api, err := dynamic.NewForConfig(&dynamicConfig)
	if err != nil {
		return base.Result{}, err
	}
	client, err := discovery.NewDiscoveryClientForConfig(cfg)
	if err != nil {
		return base.Result{}, err
	}
	mapper := restmapper.NewDeferredDiscoveryRESTMapper(memory.NewMemCacheClient(client))
	var results []base.Result
	for i := range objects {
		obj := &objects[i]
		mapping, err := mapper.RESTMapping(obj.GroupVersionKind().GroupKind(), obj.GroupVersionKind().Version)
		if meta.IsNoMatchError(err) {
			continue
		} else if err != nil {
			return base.Result{}, err
		}
		resource := api.Resource(mapping.Resource).Namespace(obj.GetNamespace())
		result, err := createMissing(ctx, resource, obj)
		if err != nil {
			return base.Result{}, err
		}
		results = append(results, result)
	}
	return compose.Merge(results...), nil
}

func createMissing(ctx context.Context, resource dynamic.ResourceInterface, obj *unstructured.Unstructured) (base.Result, error) {
	name := obj.GetName()
	failed := func(operation string, err error) (base.Result, error) {
		if ctx.Err() != nil {
			return base.Result{}, ctx.Err()
		}
		// The API error body can contain confidential declaration values.
		message := operation + " " + obj.GetKind() + "/" + name + ": " + string(apierrors.ReasonForError(err))
		if apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) || apierrors.IsInvalid(err) || apierrors.IsBadRequest(err) {
			return base.Result{State: base.Blocked, Message: message}, nil
		}
		return base.Result{}, errors.New(message)
	}

	_, err := resource.Get(ctx, name, metav1.GetOptions{})
	if err == nil {
		return base.Result{State: base.Converged}, nil
	}
	if !apierrors.IsNotFound(err) {
		return failed("get", err)
	}

	// Apply avoids the API server's delay on POST for a newly established CRD.
	// Version zero prevents a concurrent creation from turning it into an update.
	want := obj.DeepCopy()
	want.SetResourceVersion("0")
	_, err = resource.Apply(ctx, name, want, metav1.ApplyOptions{FieldManager: "chomage-publish"})
	if apierrors.IsConflict(err) || apierrors.IsAlreadyExists(err) || apierrors.IsInvalid(err) {
		// Kubernetes can reject version zero as Invalid when the object now exists.
		if _, readErr := resource.Get(ctx, name, metav1.GetOptions{}); readErr == nil {
			return base.Result{State: base.Pending}, nil
		} else if !apierrors.IsNotFound(readErr) {
			return failed("get", readErr)
		}
	}
	if err != nil {
		return failed("apply", err)
	}
	slog.DebugContext(ctx, "Created declaration in Resources",
		"kind", obj.GroupVersionKind().GroupKind().String(),
		"name", name, "namespace", obj.GetNamespace())
	return base.Result{State: base.Pending}, nil
}
