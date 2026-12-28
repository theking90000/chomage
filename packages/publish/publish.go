package publish

import (
	"context"
	"log/slog"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/discovery/cached/memory"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/restmapper"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/theking90000/chomage/base"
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
	api, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return base.Result{}, err
	}
	client, err := discovery.NewDiscoveryClientForConfig(cfg)
	if err != nil {
		return base.Result{}, err
	}
	mapper := restmapper.NewDeferredDiscoveryRESTMapper(memory.NewMemCacheClient(client))
	result := base.Result{State: base.Converged}
	for _, obj := range objects {
		mapping, err := mapper.RESTMapping(obj.GroupVersionKind().GroupKind(), obj.GroupVersionKind().Version)
		if meta.IsNoMatchError(err) {
			continue
		} else if err != nil {
			return base.Result{}, err
		}
		_, err = api.Resource(mapping.Resource).Namespace(obj.GetNamespace()).Create(ctx, &obj, metav1.CreateOptions{})
		if err == nil {
			slog.DebugContext(ctx, "Created declaration in Resources",
				"kind", obj.GroupVersionKind().GroupKind().String(),
				"name", obj.GetName(), "namespace", obj.GetNamespace())
			result.State = base.Pending
		} else if !apierrors.IsAlreadyExists(err) {
			return base.Result{State: base.Blocked, Message: "create " + obj.GetKind() + "/" + obj.GetName() + ": " + string(apierrors.ReasonForError(err))}, nil
		}
	}
	return result, nil
}
