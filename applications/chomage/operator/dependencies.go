package main

import (
	"context"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"

	"github.com/theking90000/chomage/configuration/intent"
	fluxsource "github.com/theking90000/chomage/integrations/flux/source"
)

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

func platformRequest(_ context.Context, o client.Object) []ctrl.Request {
	return []ctrl.Request{{NamespacedName: client.ObjectKey{Namespace: o.GetNamespace(), Name: intent.PlatformName}}}
}

func applicationMachines(o client.Object) []string {
	if name, ok := fluxsource.Application(o.(*object).Object).MachineReference(); ok && name != "" {
		return []string{name}
	}
	return nil
}

func (c controller) referencingMachine(ctx context.Context, machine client.Object) []ctrl.Request {
	return requestsFor(ctx, c.Client, "Application", machine.GetNamespace(), client.MatchingFields{"machine": machine.GetName()})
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

func setupApplication(ctx context.Context, mgr ctrl.Manager) error {
	c := controller{Client: mgr.GetClient(), live: mgr.GetAPIReader()}
	if err := mgr.GetFieldIndexer().IndexField(ctx, resource("Application"), "machine", applicationMachines); err != nil {
		return err
	}
	// Requeue by name even when an existing release loses its owner reference.
	return ctrl.NewControllerManagedBy(mgr).Named("application").For(resource("Application")).
		Watches(resource("HelmRelease"), &handler.EnqueueRequestForObject{}).
		Watches(resource("Machine"), handler.EnqueueRequestsFromMapFunc(c.referencingMachine)).
		Watches(resource("Cluster"), handler.EnqueueRequestsFromMapFunc(platformRequest)).
		Complete(c)
}

// A bad reference never authorizes a change to the last owned release.
func (c controller) machineReady(ctx context.Context, app *object) (bool, error) {
	name, valid := fluxsource.Application(app.Object).MachineReference()
	if !valid {
		return false, c.status(ctx, app, "False", "InvalidMachineReference")
	}
	if name == "" {
		return true, nil
	}
	machine := resource("Machine")
	err := c.live.Get(ctx, client.ObjectKey{Namespace: app.GetNamespace(), Name: name}, machine)
	switch {
	case apierrors.IsNotFound(err):
		return false, c.status(ctx, app, "Unknown", "MachineNotFound")
	case err != nil:
		_ = c.status(ctx, app, "Unknown", "MachineReadFailed")
		return false, diagnostic("read-machine", err)
	case machine.GetDeletionTimestamp() != nil:
		return false, c.status(ctx, app, "Unknown", "MachineTerminating")
	case !intent.Address(specString(machine, "address")):
		return false, c.status(ctx, app, "False", "InvalidMachine")
	}
	return true, nil
}
