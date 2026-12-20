package main

import (
	"context"
	"reflect"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"

	"github.com/theking90000/chomage/configuration/intent"
	fluxsource "github.com/theking90000/chomage/integrations/flux/source"
)

type applicationController struct {
	client.Client
	// Use the cache for queue lookups and live reads for reconciliation.
	live client.Reader
}

func setupApplication(ctx context.Context, mgr ctrl.Manager) error {
	c := applicationController{Client: mgr.GetClient(), live: mgr.GetAPIReader()}
	if err := mgr.GetFieldIndexer().IndexField(ctx, resource("Application"), "machine", applicationMachines); err != nil {
		return err
	}
	if err := mgr.GetFieldIndexer().IndexField(ctx, resource("Application"), "registry", func(o client.Object) []string {
		return []string{fluxsource.Application(o.(*object).Object).Package.Registry}
	}); err != nil {
		return err
	}
	// Requeue by name even when an existing release loses its owner reference.
	return setupController(ctx, mgr, "Application", c, map[string]handler.EventHandler{
		"HelmRelease": &handler.EnqueueRequestForObject{},
		"Machine":     handler.EnqueueRequestsFromMapFunc(c.referencingMachine),
		"Registry": handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, o client.Object) []ctrl.Request {
			return requestsFor(ctx, c.Client, "Application", o.GetNamespace(), client.MatchingFields{"registry": o.GetName()})
		}),
		"Cluster": handler.EnqueueRequestsFromMapFunc(platformRequest),
	})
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

func (c applicationController) referencingMachine(ctx context.Context, machine client.Object) []ctrl.Request {
	return requestsFor(ctx, c.Client, "Application", machine.GetNamespace(), client.MatchingFields{"machine": machine.GetName()})
}

// Both the platform source and the application installers have get-only
// grants. Recheck a missing installer without polling every healthy release.
func (c applicationController) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var result ctrl.Result
	err := runOnce(ctx, req, func(ctx context.Context, key client.ObjectKey) error {
		return c.reconcile(ctx, key, &result)
	})
	if err != nil {
		return ctrl.Result{}, err
	}
	if req.Name == intent.PlatformName {
		result.RequeueAfter = 30 * time.Second
	}
	return result, nil
}

func (c applicationController) reconcile(ctx context.Context, key client.ObjectKey, result *ctrl.Result) error {
	app := resource("Application")
	err := c.live.Get(ctx, key, app)
	if apierrors.IsNotFound(err) {
		return nil
	} // Kubernetes collects the dependent.
	if err != nil || app.GetDeletionTimestamp() != nil {
		return diagnostic("read-application", err)
	}
	declaration := fluxsource.Application(app.Object)
	desired := releaseFor(app, declaration)
	if desired == nil && (app.GetName() != intent.PlatformName || !declaration.ValidPlatform()) {
		return c.status(ctx, app, "False", "InvalidApplication")
	}
	registry := resource("Registry")
	err = c.live.Get(ctx, client.ObjectKey{Namespace: key.Namespace, Name: declaration.Package.Registry}, registry)
	if apierrors.IsNotFound(err) || registry.GetDeletionTimestamp() != nil {
		return c.status(ctx, app, "Unknown", "RegistryNotFound")
	}
	if err != nil {
		return diagnostic("read-registry", err)
	}
	r := intent.Registry{Repository: specString(registry, "repository"), Credential: specString(registry, "credential")}
	path, ok := r.Path(declaration.Package)
	if !ok {
		return c.status(ctx, app, "False", "InvalidPackage")
	}
	if desired != nil {
		if ok, err := c.machineReady(ctx, app, declaration); !ok {
			return err
		}
		installer := &object{Object: fields{"apiVersion": "v1", "kind": "ServiceAccount"}}
		account := client.ObjectKey{Namespace: key.Namespace, Name: intent.ApplicationNamespace(key.Name)}
		err := c.live.Get(ctx, account, installer)
		switch {
		case apierrors.IsNotFound(err), installer.GetDeletionTimestamp() != nil:
			result.RequeueAfter = 30 * time.Second
			return ready(ctx, c.Client, app, "Unknown", "BootstrapRequired", "Run chomage to provision the application namespace and installer")
		case err != nil:
			_ = c.status(ctx, app, "Unknown", "InstallerReadFailed")
			return diagnostic("read-installer", err)
		case !managedSource(installer):
			result.RequeueAfter = 30 * time.Second
			return c.status(ctx, app, "False", "OwnershipConflict")
		}
	}
	// A valid declaration owns either one same-name workload release or none.
	// An invalid declaration is never evidence that a workload should be removed.
	current := resource("HelmRelease")
	err = c.live.Get(ctx, key, current)
	switch {
	case apierrors.IsNotFound(err) && desired == nil:
		return c.reconcileSource(ctx, app, registry, "oci://"+path, declaration.Digest)
	case apierrors.IsNotFound(err):
		err = c.Create(ctx, desired, client.FieldOwner(intent.OperatorName))
	case err != nil:
		_ = c.status(ctx, app, "Unknown", "ReleaseReadFailed")
		return diagnostic("read-helmrelease", err)
	case current.GetDeletionTimestamp() != nil:
		return c.status(ctx, app, "Unknown", "Terminating")
	case !ownedRelease(current, app):
		return c.status(ctx, app, "False", "ReleaseNameConflict")
	case desired == nil:
		uid, rv := current.GetUID(), current.GetResourceVersion()
		if uid == "" || rv == "" || specString(current, "serviceAccountName") != intent.ApplicationNamespace(key.Name) {
			return c.status(ctx, app, "False", "ReleaseNameConflict")
		}
		err = client.IgnoreNotFound(c.Delete(ctx, current, client.Preconditions{UID: &uid, ResourceVersion: &rv}))
		if err == nil {
			return c.status(ctx, app, "Unknown", "Terminating")
		}
	case !reflect.DeepEqual(current.Object["spec"], desired.Object["spec"]):
		// Preserve Flux finalizers and use the observed resourceVersion for concurrency.
		current.Object["spec"] = desired.Object["spec"]
		err = c.Update(ctx, current, client.FieldOwner(intent.OperatorName))
	default:
		switch fluxsource.Health(current.Object) {
		case fluxsource.Ready:
			return c.status(ctx, app, "True", "ReleaseReady")
		case fluxsource.Failed:
			return c.status(ctx, app, "False", "ReleaseNotReady")
		}
	}
	if err != nil {
		// A lost response can follow a committed write. Reobserve on retry.
		if apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) || apierrors.IsInvalid(err) || apierrors.IsBadRequest(err) {
			_ = c.status(ctx, app, "False", "ReleaseRejected")
		} else {
			_ = c.status(ctx, app, "Unknown", "ReleaseWriteUnconfirmed")
		}
		return diagnostic("write-helmrelease", err)
	}
	return c.status(ctx, app, "Unknown", "WaitingForHelm")
}

// A bad reference never authorizes a change to the last owned release.
func (c applicationController) machineReady(ctx context.Context, app *object, declaration intent.Application) (bool, error) {
	name, valid := declaration.MachineReference()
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
	}
	return true, nil
}

func releaseFor(app metav1.Object, a intent.Application) *object {
	name := app.GetName()
	if app.GetUID() == "" || a.Digest != "" || intent.BootstrapApplication(name) || !intent.ValidApplication(name, a.Package, a.Version) {
		return nil
	}
	target := intent.ApplicationNamespace(name)
	release := &object{Object: fields{
		"apiVersion": "helm.toolkit.fluxcd.io/v2", "kind": "HelmRelease",
		"spec": fields{
			"interval": "10m", "releaseName": name, "serviceAccountName": target,
			"targetNamespace": target, "storageNamespace": target,
			"postRenderers":  []any{fields{"kustomize": fields{"patches": workloadPatches()}}},
			"chart":          fields{"spec": fields{"chart": a.Package.Name, "version": a.Version, "sourceRef": fields{"kind": "HelmRepository", "name": a.Package.Registry}}},
			"driftDetection": fields{"mode": "enabled"}, "install": fields{"crds": "Skip"}, "upgrade": fields{"crds": "Skip"},
		},
	}}
	if a.Values != nil {
		release.Object["spec"].(fields)["values"] = a.Values
	}
	release.SetName(name)
	release.SetNamespace(app.GetNamespace())
	release.SetOwnerReferences([]metav1.OwnerReference{{
		APIVersion: intent.LocalAPIVersion, Kind: "Application", Name: name, UID: app.GetUID(), Controller: new(true),
	}})
	return release
}

// Keep the runtime account independent of chart values. Charts that need
// an audience-specific token must explicitly project one into their pods.
func workloadPatches() []any {
	const patch = `[
  {"op":"add","path":"/spec/template/spec/serviceAccountName","value":"` + intent.ApplicationAccount + `"},
  {"op":"add","path":"/spec/template/spec/automountServiceAccountToken","value":false}
]`
	var patches []any
	for _, kind := range []string{"Deployment", "StatefulSet", "DaemonSet"} {
		patches = append(patches, fields{
			"target": fields{"group": "apps", "version": "v1", "kind": kind},
			"patch":  patch,
		})
	}
	return patches
}

func ownedRelease(hr, app *object) bool {
	ref := metav1.GetControllerOf(hr)
	return ref != nil && ref.APIVersion == intent.LocalAPIVersion && ref.Kind == "Application" &&
		ref.Name == app.GetName() && ref.UID != "" && ref.UID == app.GetUID()
}

func (c applicationController) status(ctx context.Context, app *object, state, reason string) error {
	return ready(ctx, c.Client, app, state, reason, "")
}
