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
	// Requeue by name even when an existing release loses its owner reference.
	return watchApplications(ctx, mgr, c, map[string]handler.EventHandler{
		"HelmRelease": &handler.EnqueueRequestForObject{},
		"Machine":     handler.EnqueueRequestsFromMapFunc(c.referencingMachine),
		"Cluster":     handler.EnqueueRequestsFromMapFunc(platformRequest),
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

// Delegated platform updates depend on the OCI source outside our watch namespace.
func (c applicationController) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	err := runOnce(ctx, req, func(ctx context.Context, key client.ObjectKey) error {
		return c.reconcile(ctx, key)
	})
	if err != nil {
		return ctrl.Result{}, err
	}
	if req.Name == intent.PlatformName {
		return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
	}
	return ctrl.Result{}, nil
}

func (c applicationController) reconcile(ctx context.Context, key client.ObjectKey) error {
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
		installer := resource("ServiceAccount")
		account := client.ObjectKey{Namespace: key.Namespace, Name: specString(desired, "serviceAccountName")}
		err := c.live.Get(ctx, account, installer)
		if err != nil && !apierrors.IsNotFound(err) {
			_ = c.status(ctx, app, "Unknown", "InstallerReadFailed")
			return diagnostic("read-installer", err)
		}
		if err != nil || !installerReady(installer, app, registry) {
			return ready(ctx, c.Client, app, "Unknown", "WaitingForInstaller", "Waiting for the provisioner to prepare this Application and Registry")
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
	case desired == nil || !ownedRelease(current, app):
		return c.status(ctx, app, "False", "ReleaseNameConflict")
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
	if !intent.UUID(string(app.GetUID())) || a.Digest != "" || name == intent.PlatformName || !intent.ValidApplication(name, a.Package, a.Version) {
		return nil
	}
	identity := intent.IdentityForApplication(name, string(app.GetUID()))
	release := &object{Object: fields{
		"apiVersion": "helm.toolkit.fluxcd.io/v2", "kind": "HelmRelease",
		"spec": fields{
			"interval": "10m", "releaseName": name, "serviceAccountName": identity.Installer,
			"targetNamespace": identity.Namespace, "storageNamespace": identity.Namespace,
			"postRenderers":  []any{fields{"kustomize": fields{"patches": workloadPatches(identity.Runtime)}}},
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
func workloadPatches(account string) []any {
	patch := `[
  {"op":"add","path":"/spec/template/spec/serviceAccountName","value":"` + account + `"},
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
