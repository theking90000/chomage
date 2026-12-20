package main

import (
	"context"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"

	"github.com/theking90000/chomage/configuration/intent"
	fluxsource "github.com/theking90000/chomage/integrations/flux/source"
)

type permissionController struct {
	client.Client
	live client.Reader
}

func setupPermission(ctx context.Context, mgr ctrl.Manager) error {
	c := permissionController{Client: mgr.GetClient(), live: mgr.GetAPIReader()}
	if err := mgr.GetFieldIndexer().IndexField(ctx, resource("Permission"), "application", func(o client.Object) []string {
		return []string{specString(o, "application")}
	}); err != nil {
		return err
	}
	return setupController(ctx, mgr, "Permission", c, map[string]handler.EventHandler{
		"Application": handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, app client.Object) []ctrl.Request {
			return requestsFor(ctx, c.Client, "Permission", app.GetNamespace(), client.MatchingFields{"application": app.GetName()})
		}),
		"Cluster": handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, cluster client.Object) []ctrl.Request {
			return requestsFor(ctx, c.Client, "Permission", cluster.GetNamespace())
		}),
	})
}

// Bootstrap owns editor grants. Poll only the two named objects for each live grant
// so bootstrap changes and drift are visible without a list or watch grant.
func (c permissionController) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var result ctrl.Result
	err := runOnce(ctx, req, func(ctx context.Context, key client.ObjectKey) error {
		obj := resource("Permission")
		if err := c.Get(ctx, key, obj); err != nil || obj.GetDeletionTimestamp() != nil {
			return diagnostic("read-permission", client.IgnoreNotFound(err))
		}
		if err := c.observe(ctx, obj); err != nil {
			return err
		}
		result.RequeueAfter = 30 * time.Second
		return nil
	})
	return result, err
}

func (c permissionController) observe(ctx context.Context, obj *object) error {
	status := func(state, reason, message string) error {
		return ready(ctx, c.Client, obj, state, reason, message)
	}
	spec, _ := obj.Object["spec"].(fields)
	var p intent.Permission
	if !intent.Name(obj.GetName()) || runtime.DefaultUnstructuredConverter.FromUnstructuredWithValidation(spec, &p, true) != nil || p.Validate() != nil {
		return status("False", "InvalidPermission", "Check the Application name and editor rules")
	}
	app := resource("Application")
	err := c.Get(ctx, client.ObjectKey{Namespace: obj.GetNamespace(), Name: p.Application}, app)
	switch {
	case apierrors.IsNotFound(err), app.GetDeletionTimestamp() != nil:
		return status("False", "ApplicationMissing", "The referenced Application is absent or terminating")
	case err != nil:
		_ = status("Unknown", "ApplicationReadFailed", "")
		return diagnostic("read-application", err)
	}
	cluster, err := instanceCluster(ctx, c.Client, obj.GetNamespace())
	if err != nil {
		_ = status("Unknown", "ClusterReadFailed", "")
		return err
	}
	if cluster == nil {
		return status("Unknown", "ClusterNotReady", "Expected one active Cluster in the workload namespace")
	}
	syncNS, _, ok := fluxsource.Delegation(cluster.Object)
	if !ok {
		return status("False", "InvalidCluster", "Check the Cluster sync namespace")
	}
	if !intent.UUID(string(app.GetUID())) {
		return status("Unknown", "InvalidApplicationUID", "The Application identity could not be verified")
	}
	role, binding := fluxsource.PermissionGrant(syncNS, obj.GetName(), p, string(app.GetUID()))
	var instance string
	for _, desired := range []client.Object{&role, &binding} {
		want, err := runtime.DefaultUnstructuredConverter.ToUnstructured(desired)
		if err != nil {
			return err
		}
		live := &object{}
		live.SetGroupVersionKind(desired.GetObjectKind().GroupVersionKind())
		err = c.live.Get(ctx, client.ObjectKeyFromObject(desired), live)
		if err != nil && !apierrors.IsNotFound(err) {
			_ = status("Unknown", "GrantReadFailed", "")
			return diagnostic("read-permission-grant", err)
		}
		uid := live.GetLabels()["chomage.dev/instance"]
		if err != nil || !managedSource(live) || instance != "" && instance != uid || !fluxsource.PermissionMatches(want, live.Object) {
			return status("False", "BootstrapRequired", "Run chomage to reconcile the editor Role and RoleBinding")
		}
		instance = uid
	}
	return status("True", "GrantReady", "The editor Role and RoleBinding match this Permission")
}
