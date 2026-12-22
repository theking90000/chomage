package controller

import (
	"context"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/intent"
)

func Resource(kind string) *unstructured.Unstructured {
	obj := &unstructured.Unstructured{}
	switch kind {
	case "ServiceAccount", "ConfigMap":
		obj.SetAPIVersion("v1")
	case "OCIRepository":
		obj.SetAPIVersion("source.toolkit.fluxcd.io/v1")
	case "Kustomization":
		obj.SetAPIVersion("kustomize.toolkit.fluxcd.io/v1")
	case "HelmRelease":
		obj.SetAPIVersion("helm.toolkit.fluxcd.io/v2")
	default:
		obj.SetAPIVersion(intent.APIVersion(strings.TrimSuffix(kind, "List")))
	}
	obj.SetKind(kind)
	return obj
}

func BootstrapOwned(source client.Object) bool {
	labels := source.GetLabels()
	return source.GetUID() != "" && source.GetResourceVersion() != "" && source.GetDeletionTimestamp() == nil &&
		labels["chomage.dev/owner"] == "bootstrap" && coreapi.UUID(labels["chomage.dev/instance"])
}

func SpecString(o client.Object, field string) string {
	v, _, _ := unstructured.NestedString(o.(*unstructured.Unstructured).Object, "spec", field)
	return v
}

// The loader requires exactly one Cluster. Never select one by list order,
// or treat a replacement and a terminating Cluster as one declaration.
func InstanceCluster(ctx context.Context, reader client.Reader, ns string) (*unstructured.Unstructured, error) {
	var list unstructured.UnstructuredList
	list.SetGroupVersionKind(Resource("ClusterList").GroupVersionKind())
	if err := reader.List(ctx, &list, client.InNamespace(ns)); err != nil {
		return nil, Diagnostic("list-clusters", err)
	}
	if len(list.Items) != 1 || list.GetContinue() != "" || list.Items[0].GetDeletionTimestamp() != nil ||
		!coreapi.Name(list.Items[0].GetName()) {
		return nil, nil
	}
	return &list.Items[0], nil
}

func RequestsFor(ctx context.Context, reader client.Reader, kind, ns string, opts ...client.ListOption) []ctrl.Request {
	var list unstructured.UnstructuredList
	list.SetGroupVersionKind(Resource(kind + "List").GroupVersionKind())
	if err := reader.List(ctx, &list, append(opts, client.InNamespace(ns))...); err != nil {
		ctrl.LoggerFrom(ctx).Info("Dependency lookup failed, retrying on resync", "kind", kind)
		return nil
	}
	var requests []ctrl.Request
	for i := range list.Items {
		requests = append(requests, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(&list.Items[i])})
	}
	return requests
}
