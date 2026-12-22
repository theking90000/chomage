package main

import (
	"context"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/editor/api"
	"github.com/theking90000/chomage/configuration/intent"
	fluxsource "github.com/theking90000/chomage/integrations/flux/source"
	"github.com/theking90000/chomage/integrations/kubernetes/controller"
)

type fields = map[string]any

type permissionController struct {
	client.Client
	live client.Reader
}

func main() { controller.Main("chomage-permission", setupPermission) }

func setupPermission(ctx context.Context, mgr ctrl.Manager) error {
	c := permissionController{Client: mgr.GetClient(), live: mgr.GetAPIReader()}
	if err := mgr.GetFieldIndexer().IndexField(ctx, controller.Resource("Permission"), "application", func(o client.Object) []string {
		return []string{controller.SpecString(o, "application")}
	}); err != nil {
		return err
	}
	return controller.Watch(ctx, mgr, "Permission", c, map[string]handler.EventHandler{
		"Application": handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, app client.Object) []ctrl.Request {
			return controller.RequestsFor(ctx, c.Client, "Permission", app.GetNamespace(), client.MatchingFields{"application": app.GetName()})
		}),
	})
}

// Bootstrap owns editor grants. Poll only the two named objects for each live grant
// so bootstrap changes and drift are visible without a list or watch grant.
func (c permissionController) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var result ctrl.Result
	err := controller.RunOnce(ctx, req, func(ctx context.Context, key client.ObjectKey) error {
		obj := controller.Resource("Permission")
		if err := c.Get(ctx, key, obj); err != nil || obj.GetDeletionTimestamp() != nil {
			return controller.Diagnostic("read-permission", client.IgnoreNotFound(err))
		}
		if err := c.observe(ctx, obj); err != nil {
			return err
		}
		result.RequeueAfter = 30 * time.Second
		return nil
	})
	return result, err
}

func (c permissionController) observe(ctx context.Context, obj *unstructured.Unstructured) error {
	status := func(state, reason, message string) error {
		return controller.Ready(ctx, c.Client, obj, state, reason, message)
	}
	spec, _ := obj.Object["spec"].(fields)
	var p editorapi.Permission
	// Admission has checked external resource names. This controller only
	// compares the explicit rules with the grants approved by bootstrap.
	if !coreapi.Name(obj.GetName()) || runtime.DefaultUnstructuredConverter.FromUnstructuredWithValidation(spec, &p, true) != nil ||
		p.ValidateDeclaration(intent.DistributionCatalog()) != nil {
		return status("False", "InvalidPermission", "Check the Application name and editor rules")
	}
	app := controller.Resource("Application")
	err := c.Get(ctx, client.ObjectKey{Namespace: obj.GetNamespace(), Name: p.Application}, app)
	switch {
	case apierrors.IsNotFound(err), app.GetDeletionTimestamp() != nil:
		return status("False", "ApplicationMissing", "Application/"+p.Application+" is absent or terminating. Check the reference and Flux sync")
	case err != nil:
		_ = status("Unknown", "ApplicationReadFailed", "Cannot read Application/"+p.Application+". Retrying the grant check")
		return controller.Diagnostic("read-application", err)
	}
	if controller.SpecString(app, "namespace") != coreapi.IsolatedNamespace {
		return status("False", "IsolationRequired", "Editor access requires an isolated Application namespace")
	}
	if !coreapi.UUID(string(app.GetUID())) {
		return status("Unknown", "InvalidApplicationUID", "The Application identity could not be verified")
	}
	role, binding := fluxsource.PermissionGrant(coreapi.DefaultSync, obj.GetName(), p, string(app.GetUID()))
	var instance string
	for _, desired := range []client.Object{&role, &binding} {
		want, err := runtime.DefaultUnstructuredConverter.ToUnstructured(desired)
		if err != nil {
			return err
		}
		live := &unstructured.Unstructured{}
		live.SetGroupVersionKind(desired.GetObjectKind().GroupVersionKind())
		name := live.GetKind() + "/" + desired.GetName()
		err = c.live.Get(ctx, client.ObjectKeyFromObject(desired), live)
		if apierrors.IsNotFound(err) {
			return status("False", "BootstrapRequired", name+" is missing. Run chomage to create the editor grant")
		}
		if err != nil {
			_ = status("Unknown", "GrantReadFailed", "Cannot read "+name+". Retrying the grant check")
			return controller.Diagnostic("read-permission-grant", err)
		}
		uid := live.GetLabels()["chomage.dev/instance"]
		if live.GetDeletionTimestamp() != nil {
			return status("Unknown", "GrantTerminating", name+" is terminating. The controller will recheck the grant")
		}
		if !controller.BootstrapOwned(live) || instance != "" && instance != uid {
			return status("False", "OwnershipConflict", "Inspect bootstrap ownership of "+name+" in "+coreapi.DefaultSync)
		}
		if !fluxsource.PermissionMatches(want, live.Object) {
			return status("False", "GrantDrift", name+" differs from this Permission. Review chomage --plan and run chomage")
		}
		instance = uid
	}
	return status("True", "GrantReady", "The editor Role and RoleBinding match this Permission")
}
