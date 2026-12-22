package main

import (
	"context"
	"reflect"
	"time"

	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/core/definitions"
	"github.com/theking90000/chomage/distribution"
	fluxsource "github.com/theking90000/chomage/integrations/flux/source"
	"github.com/theking90000/chomage/integrations/kubernetes/controller"
)

type object = unstructured.Unstructured
type fields = map[string]any

type applicationController struct {
	client.Client
	// Use the cache for queue lookups and live reads for reconciliation.
	live client.Reader
}

func main() { controller.Main(coreapi.OperatorName, setupApplication) }

func setupApplication(ctx context.Context, mgr ctrl.Manager) error {
	c := applicationController{Client: mgr.GetClient(), live: mgr.GetAPIReader()}
	for field, index := range map[string]client.IndexerFunc{
		"machine": applicationMachines,
		"registry": func(o client.Object) []string {
			return []string{fluxsource.Application(o.(*object).Object).Package.Registry}
		},
		"installer": applicationInstallerIndex,
	} {
		if err := mgr.GetFieldIndexer().IndexField(ctx, controller.Resource("Application"), field, index); err != nil {
			return err
		}
	}
	// Requeue by name even when an existing release loses its owner reference.
	return controller.Watch(ctx, mgr, "Application", c, map[string]handler.EventHandler{
		"Registry":       c.dependency("registry"),
		"ServiceAccount": c.dependency("installer"),
		"HelmRelease":    &handler.EnqueueRequestForObject{},
		"Machine":        c.dependency("machine"),
		"Cluster":        handler.EnqueueRequestsFromMapFunc(platformRequest),
	})
}

func platformRequest(_ context.Context, o client.Object) []ctrl.Request {
	return []ctrl.Request{{NamespacedName: client.ObjectKey{Namespace: o.GetNamespace(), Name: coreapi.PlatformName}}}
}

func applicationMachines(o client.Object) []string {
	if name, ok := fluxsource.Application(o.(*object).Object).MachineReference(); ok && name != "" {
		return []string{name}
	}
	return nil
}

// A single installer serves all Applications in the same workload namespace.
func applicationInstallerIndex(o client.Object) []string {
	if o.GetName() == coreapi.PlatformName {
		return nil
	}
	return []string{fluxsource.Application(o.(*object).Object).WorkloadNamespace(o.GetName())}
}

func (c applicationController) dependency(field string) handler.EventHandler {
	return handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, o client.Object) []ctrl.Request {
		return controller.RequestsFor(ctx, c.Client, "Application", o.GetNamespace(), client.MatchingFields{field: o.GetName()})
	})
}

// Bootstrap approvals and platform delivery depend on get-only resources.
func (c applicationController) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var result ctrl.Result
	err := controller.RunOnce(ctx, req, func(ctx context.Context, key client.ObjectKey) error {
		app := controller.Resource("Application")
		if err := c.live.Get(ctx, key, app); err != nil || app.GetDeletionTimestamp() != nil {
			return controller.Diagnostic("read-application", client.IgnoreNotFound(err))
		}
		if err := c.reconcile(ctx, app); err != nil {
			return err
		}
		result.RequeueAfter = 30 * time.Second
		return nil
	})
	return result, err
}

func (c applicationController) reconcile(ctx context.Context, app *object) error {
	key := client.ObjectKeyFromObject(app)
	declaration := fluxsource.Application(app.Object)
	if !ordinaryApplication(app, declaration) && (key.Name != coreapi.PlatformName || !declaration.ValidPlatform()) {
		return c.status(ctx, app, "InvalidApplication")
	}
	registry := controller.Resource("Registry")
	err := c.live.Get(ctx, client.ObjectKey{Namespace: key.Namespace, Name: declaration.Package.Registry}, registry)
	if apierrors.IsNotFound(err) || registry.GetDeletionTimestamp() != nil {
		return c.status(ctx, app, "RegistryNotFound")
	}
	if err != nil {
		_ = c.status(ctx, app, "RegistryReadFailed")
		return controller.Diagnostic("read-registry", err)
	}
	r := coreapi.Registry{Repository: controller.SpecString(registry, "repository"), Credential: controller.SpecString(registry, "credential")}
	if spec, _ := registry.Object["spec"].(fields); !r.Valid() || spec["credential"] != nil && r.Credential == "" {
		return c.status(ctx, app, "RegistryInvalid")
	}
	path, ok := r.Path(declaration.Package)
	if !ok {
		return c.status(ctx, app, "InvalidPackage")
	}
	// Never move an installed release. Flux would uninstall it before
	// installing in the new namespace, risking the application's data.
	current := controller.Resource("HelmRelease")
	err = c.live.Get(ctx, key, current)
	missing := apierrors.IsNotFound(err)
	switch {
	case missing && key.Name == coreapi.PlatformName:
		return c.reconcileSource(ctx, app, registry, "oci://"+path, declaration.Digest)
	case err != nil && !missing:
		_ = c.status(ctx, app, "ReleaseReadFailed")
		return controller.Diagnostic("read-helmrelease", err)
	case !missing && current.GetDeletionTimestamp() != nil:
		return c.status(ctx, app, "Terminating")
	case !missing && (key.Name == coreapi.PlatformName || !ownedByApplication(current, app)):
		return c.status(ctx, app, "ReleaseNameConflict")
	}
	if !fluxsource.SyncedBy(app.Object, coreapi.PlatformName, coreapi.DefaultSync) {
		return c.status(ctx, app, "ApplicationOwnershipConflict")
	}
	target := declaration.WorkloadNamespace(key.Name)
	if !missing && (controller.SpecString(current, "targetNamespace") != target || controller.SpecString(current, "storageNamespace") != target || controller.SpecString(current, "serviceAccountName") != target) {
		return c.status(ctx, app, "ReleasePlacementConflict")
	}
	if !fluxsource.SyncedBy(registry.Object, coreapi.PlatformName, coreapi.DefaultSync) {
		return c.status(ctx, app, "RegistryOwnershipConflict")
	}
	if ok, err := c.machineReady(ctx, app, declaration); !ok {
		return err
	}
	instance, err := c.authorized(ctx, app, declaration, r, target)
	if instance == "" {
		return err
	}
	desired := releaseFor(app, declaration, r, path)
	switch {
	case missing:
		err = c.Create(ctx, desired)
	case !reflect.DeepEqual(current.Object["spec"], desired.Object["spec"]):
		// Preserve Flux finalizers and use the observed resourceVersion for concurrency.
		current.Object["spec"] = desired.Object["spec"]
		err = c.Update(ctx, current)
	default:
		digest := definitions.Digest(current.Object, declaration.Digest)
		definitions := "WaitingForDefinitions"
		if digest != "" {
			definitions, err = c.reconcileDefinitions(ctx, app, instance, r, path, digest)
			if err != nil {
				_ = c.status(ctx, app, "DefinitionsUnavailable")
				return err
			}
			if definitions == "DefinitionOwnershipConflict" || definitions == "DefinitionsFailed" {
				return c.status(ctx, app, definitions)
			}
		}
		switch fluxsource.HealthAtRevision(current.Object, declaration.Digest) {
		case fluxsource.Ready:
			status, _ := current.Object["status"].(fields)
			if declaration.Digest != "" && status["lastAttemptedRevisionDigest"] != declaration.Digest {
				return c.status(ctx, app, "WaitingForHelm")
			}
			if definitions != "" {
				return c.status(ctx, app, definitions)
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
		return controller.Diagnostic("write-helmrelease", err)
	}
	return c.status(ctx, app, "WaitingForHelm")
}

// Read the actual bootstrap decision. Registry status is diagnostic and
// cannot authorize a release or conceal a failed Helm installation.
func (c applicationController) authorized(ctx context.Context, app *object, a coreapi.Application, r coreapi.Registry, target string) (string, error) {
	var approval core.ConfigMap
	key := client.ObjectKey{Namespace: app.GetNamespace(), Name: coreapi.RegistryApprovals}
	err := c.live.Get(ctx, key, &approval)
	if state, reason, _ := fluxsource.RegistryApproval(&approval, err, a.Package.Registry, r); state != "True" {
		if client.IgnoreNotFound(err) != nil {
			_ = c.status(ctx, app, reason)
			return "", controller.Diagnostic("read-approval", err)
		}
		return "", c.status(ctx, app, reason)
	}
	key.Name = target
	installer := controller.Resource("ServiceAccount")
	if err := c.live.Get(ctx, key, installer); apierrors.IsNotFound(err) {
		return "", c.status(ctx, app, "WaitingForInstaller")
	} else if err != nil {
		_ = c.status(ctx, app, "InstallerReadFailed")
		return "", controller.Diagnostic("read-installer", err)
	}
	labels := installer.GetLabels()
	if installer.GetUID() == "" || installer.GetResourceVersion() == "" || installer.GetDeletionTimestamp() != nil ||
		labels["chomage.dev/owner"] != coreapi.WorkloadOwner || labels["chomage.dev/instance"] != approval.Labels["chomage.dev/instance"] ||
		installer.Object["automountServiceAccountToken"] != false {
		return "", c.status(ctx, app, "InstallerOwnershipConflict")
	}
	if a.Namespace == coreapi.IsolatedNamespace && labels[coreapi.ApplicationUIDLabel] != string(app.GetUID()) {
		return "", c.status(ctx, app, "WaitingForInstaller")
	}
	return approval.Labels["chomage.dev/instance"], nil
}

// A bad reference never authorizes a change to the last owned release.
func (c applicationController) machineReady(ctx context.Context, app *object, declaration coreapi.Application) (bool, error) {
	name, valid := declaration.MachineReference()
	if !valid {
		return false, c.status(ctx, app, "InvalidMachineReference")
	}
	if name == "" {
		return true, nil
	}
	machine := controller.Resource("Machine")
	err := c.live.Get(ctx, client.ObjectKey{Namespace: app.GetNamespace(), Name: name}, machine)
	switch {
	case apierrors.IsNotFound(err):
		return false, c.status(ctx, app, "MachineNotFound")
	case err != nil:
		_ = c.status(ctx, app, "MachineReadFailed")
		return false, controller.Diagnostic("read-machine", err)
	case machine.GetDeletionTimestamp() != nil:
		return false, c.status(ctx, app, "MachineTerminating")
	}
	return true, nil
}

func ordinaryApplication(app metav1.Object, a coreapi.Application) bool {
	return app.GetName() != coreapi.PlatformName && coreapi.UUID(string(app.GetUID())) && coreapi.ValidNamespace(a.Namespace) &&
		coreapi.ValidApplication(app.GetName(), a.Package, a.Version) && (a.Digest == "" || coreapi.Digest(a.Digest))
}

// Flux owns the generated OCIRepository. Changing the chart and its values
// together requires only one conditional HelmRelease write.
func releaseFor(app metav1.Object, a coreapi.Application, registry coreapi.Registry, path string) *object {
	name := app.GetName()
	target := a.WorkloadNamespace(name)
	// Let Flux recover after a delayed binding or an unavailable dependency.
	action := func() fields {
		return fields{"crds": "Skip", "strategy": fields{"name": "RetryOnFailure", "retryInterval": "1m"}}
	}
	release := &object{Object: fields{
		"apiVersion": "helm.toolkit.fluxcd.io/v2", "kind": "HelmRelease",
		"spec": fields{
			"interval": "10m", "releaseName": name, "serviceAccountName": target,
			"targetNamespace": target, "storageNamespace": target,
			"chart":          definitions.ChartSource(a, registry, path),
			"driftDetection": fields{"mode": "enabled"}, "install": action(), "upgrade": action(),
		},
	}}
	if a.Namespace == coreapi.IsolatedNamespace {
		account := coreapi.ApplicationAccount(string(app.GetUID()))
		release.Object["spec"].(fields)["postRenderers"] = []any{fields{"kustomize": fields{"patches": workloadPatches(account)}}}
	}
	if a.Values != nil {
		release.Object["spec"].(fields)["values"] = a.Values
	}
	release.SetName(name)
	release.SetNamespace(app.GetNamespace())
	release.SetOwnerReferences([]metav1.OwnerReference{{
		APIVersion: distribution.APIVersion("Application"), Kind: "Application", Name: name, UID: app.GetUID(), Controller: new(true),
	}})
	return release
}

// Only isolated clients have a UID-bound runtime account. Charts needing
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

func ownedByApplication(hr, app *object) bool {
	ref := metav1.GetControllerOf(hr)
	return ref != nil && ref.APIVersion == distribution.APIVersion("Application") && ref.Kind == "Application" &&
		ref.Name == app.GetName() && ref.UID != "" && ref.UID == app.GetUID()
}

func (c applicationController) status(ctx context.Context, app *object, reason string) error {
	state, reason, message := fluxsource.ConditionFor(reason, fluxsource.Application(app.Object).Package.Registry)
	return controller.Ready(ctx, c.Client, app, state, reason, message)
}
