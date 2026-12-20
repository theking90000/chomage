package main

import (
	"context"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/theking90000/chomage/configuration/intent"
	fluxsource "github.com/theking90000/chomage/integrations/flux/source"
)

type fields = map[string]any
type object = unstructured.Unstructured

func specString(o client.Object, field string) string {
	v, _, _ := unstructured.NestedString(o.(*object).Object, "spec", field)
	return v
}

// The loader requires exactly one Cluster. Never select one by list order,
// or treat a replacement and a terminating Cluster as one declaration.
func instanceCluster(ctx context.Context, reader client.Reader, ns string) (*object, error) {
	var list unstructured.UnstructuredList
	list.SetGroupVersionKind(resource("ClusterList").GroupVersionKind())
	if err := reader.List(ctx, &list, client.InNamespace(ns)); err != nil {
		return nil, diagnostic("list-clusters", err)
	}
	if len(list.Items) != 1 || list.GetContinue() != "" || list.Items[0].GetDeletionTimestamp() != nil ||
		!intent.Name(list.Items[0].GetName()) {
		return nil, nil
	}
	return &list.Items[0], nil
}

func requestsFor(ctx context.Context, reader client.Reader, kind, ns string, opts ...client.ListOption) []ctrl.Request {
	var list unstructured.UnstructuredList
	list.SetGroupVersionKind(resource(kind + "List").GroupVersionKind())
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

// Both controllers run in separate managers watching the declaration namespace.
// Installer events signal readiness and let the provisioner resume cleanup
// even if an Application disappeared while it was offline.
func watchApplications(ctx context.Context, mgr ctrl.Manager, r reconcile.Reconciler, watches map[string]handler.EventHandler) error {
	if err := mgr.GetFieldIndexer().IndexField(ctx, resource("Application"), "registry", func(o client.Object) []string {
		return []string{fluxsource.Application(o.(*object).Object).Package.Registry}
	}); err != nil {
		return err
	}
	watches["Registry"] = handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, o client.Object) []ctrl.Request {
		return requestsFor(ctx, mgr.GetClient(), "Application", o.GetNamespace(), client.MatchingFields{"registry": o.GetName()})
	})
	watches["ServiceAccount"] = handler.EnqueueRequestsFromMapFunc(installerRequest)
	return setupController(ctx, mgr, "Application", r, watches)
}

func installerRequest(_ context.Context, sa client.Object) []ctrl.Request {
	name, ok := strings.CutPrefix(sa.GetName(), intent.ApplicationPrefix)
	if !ok || !intent.Name(name) {
		return nil
	}
	return []ctrl.Request{{NamespacedName: client.ObjectKey{Namespace: sa.GetNamespace(), Name: name}}}
}
