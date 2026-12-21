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

// Platform health and digest drift depend on Flux objects outside our watch namespace.
func (c applicationController) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	if err := runOnce(ctx, req, c.reconcile); err != nil {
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
	if !ordinaryApplication(app, declaration) && (key.Name != intent.PlatformName || !declaration.ValidPlatform()) {
		return c.status(ctx, app, "InvalidApplication")
	}
	registry := resource("Registry")
	err = c.live.Get(ctx, client.ObjectKey{Namespace: key.Namespace, Name: declaration.Package.Registry}, registry)
	if apierrors.IsNotFound(err) || registry.GetDeletionTimestamp() != nil {
		return c.status(ctx, app, "RegistryNotFound")
	}
	if err != nil {
		_ = c.status(ctx, app, "RegistryReadFailed")
		return diagnostic("read-registry", err)
	}
	r := intent.Registry{Repository: specString(registry, "repository"), Credential: specString(registry, "credential")}
	if !r.Valid() {
		return c.status(ctx, app, "RegistryInvalid")
	}
	path, ok := r.Path(declaration.Package)
	if !ok {
		return c.status(ctx, app, "InvalidPackage")
	}
	var desired *object
	if key.Name != intent.PlatformName {
		if !fluxsource.SyncedBy(app.Object, intent.PlatformName, intent.DefaultSync) {
			return c.status(ctx, app, "ApplicationOwnershipConflict")
		}
		desired = releaseFor(app, declaration, r, path)
		if ok, err := c.machineReady(ctx, app, declaration); !ok {
			return err
		}
		if reason := fluxsource.RegistryBlocker(registry.Object); reason != "" {
			return c.status(ctx, app, reason)
		}
		installer := resource("ServiceAccount")
		account := client.ObjectKey{Namespace: key.Namespace, Name: specString(desired, "serviceAccountName")}
		err := c.live.Get(ctx, account, installer)
		if err != nil && !apierrors.IsNotFound(err) {
			_ = c.status(ctx, app, "InstallerReadFailed")
			return diagnostic("read-installer", err)
		}
		if err != nil {
			return c.status(ctx, app, "WaitingForInstaller")
		}
		if !installerReady(installer, app, registry) {
			uid := installer.GetLabels()[intent.ApplicationUIDLabel]
			switch {
			case !intent.UUID(uid) || !ownedChild(installer, app.GetName(), uid):
				return c.status(ctx, app, "InstallerOwnershipConflict")
			case uid != string(app.GetUID()):
				return c.status(ctx, app, "WaitingForUninstall")
			}
			switch reason := installer.GetLabels()[problemLabel]; reason {
			case "InstallerBindingConflict", "ProvisioningConflict", "ProvisioningDenied", "ProvisioningUnconfirmed":
				return c.status(ctx, app, reason)
			}
			return c.status(ctx, app, "WaitingForInstaller")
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
		_ = c.status(ctx, app, "ReleaseReadFailed")
		return diagnostic("read-helmrelease", err)
	case current.GetDeletionTimestamp() != nil:
		return c.status(ctx, app, "Terminating")
	case desired == nil || !ownedRelease(current, app):
		return c.status(ctx, app, "ReleaseNameConflict")
	case !reflect.DeepEqual(current.Object["spec"], desired.Object["spec"]):
		// Preserve Flux finalizers and use the observed resourceVersion for concurrency.
		current.Object["spec"] = desired.Object["spec"]
		err = c.Update(ctx, current, client.FieldOwner(intent.OperatorName))
	default:
		switch fluxsource.HealthAtRevision(current.Object, declaration.Digest) {
		case fluxsource.Ready:
			status, _ := current.Object["status"].(fields)
			if declaration.Digest != "" && status["lastAttemptedRevisionDigest"] != declaration.Digest {
				return c.status(ctx, app, "WaitingForHelm")
			}
			return c.status(ctx, app, "ReleaseReady")
		case fluxsource.Stalled:
			return c.status(ctx, app, "ReleaseStalled")
		case fluxsource.Failed:
			return c.status(ctx, app, "ReleaseNotReady")
		}
	}
	if err != nil {
		// A lost response can follow a committed write. Reobserve on retry.
		if apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) || apierrors.IsInvalid(err) || apierrors.IsBadRequest(err) {
			_ = c.status(ctx, app, "ReleaseRejected")
		} else {
			_ = c.status(ctx, app, "ReleaseWriteUnconfirmed")
		}
		return diagnostic("write-helmrelease", err)
	}
	return c.status(ctx, app, "WaitingForHelm")
}

// A bad reference never authorizes a change to the last owned release.
func (c applicationController) machineReady(ctx context.Context, app *object, declaration intent.Application) (bool, error) {
	name, valid := declaration.MachineReference()
	if !valid {
		return false, c.status(ctx, app, "InvalidMachineReference")
	}
	if name == "" {
		return true, nil
	}
	machine := resource("Machine")
	err := c.live.Get(ctx, client.ObjectKey{Namespace: app.GetNamespace(), Name: name}, machine)
	switch {
	case apierrors.IsNotFound(err):
		return false, c.status(ctx, app, "MachineNotFound")
	case err != nil:
		_ = c.status(ctx, app, "MachineReadFailed")
		return false, diagnostic("read-machine", err)
	case machine.GetDeletionTimestamp() != nil:
		return false, c.status(ctx, app, "MachineTerminating")
	}
	return true, nil
}

func ordinaryApplication(app metav1.Object, a intent.Application) bool {
	return app.GetName() != intent.PlatformName && intent.UUID(string(app.GetUID())) &&
		intent.ValidApplication(app.GetName(), a.Package, a.Version) && (a.Digest == "" || intent.Digest(a.Digest))
}

// Flux owns the generated OCIRepository. Changing the chart and its values
// together requires only one conditional HelmRelease write.
func releaseFor(app metav1.Object, a intent.Application, registry intent.Registry, path string) *object {
	name := app.GetName()
	ref := fields{"tag": a.Version}
	if a.Digest != "" {
		ref = fields{"digest": a.Digest}
	}
	source := fields{"url": "oci://" + path, "ref": ref}
	if registry.Credential != "" {
		source["secretRef"] = fields{"name": intent.ChartSecret(a.Package.Registry)}
	}
	identity := intent.IdentityForApplication(name, string(app.GetUID()))
	release := &object{Object: fields{
		"apiVersion": "helm.toolkit.fluxcd.io/v2", "kind": "HelmRelease",
		"spec": fields{
			"interval": "10m", "releaseName": name, "serviceAccountName": identity.Installer,
			"targetNamespace": identity.Namespace, "storageNamespace": identity.Namespace,
			"postRenderers": []any{fields{"kustomize": fields{"patches": workloadPatches(identity.Runtime)}}},
			"chart": fields{
				"kind":     "OCIRepository",
				"metadata": fields{"labels": fields{intent.RegistryLabel: a.Package.Registry}},
				"spec":     source,
			},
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

func (c applicationController) status(ctx context.Context, app *object, reason string) error {
	state, reason, message := fluxsource.ConditionFor(reason, fluxsource.Application(app.Object).Package.Registry)
	return ready(ctx, c.Client, app, state, reason, message)
}
