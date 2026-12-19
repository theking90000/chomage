package main

import (
	"context"
	"encoding/json"
	"reflect"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/theking90000/chomage/applications/operator/reconcile"
	"github.com/theking90000/chomage/configuration/intent"
)

type fields = map[string]any
type object = unstructured.Unstructured

type controller struct {
	client.Client
	// Direct reads bypass the informer snapshot on self-update.
	live client.Reader
}

func releaseFor(app *object) *object {
	spec, _, _ := unstructured.NestedMap(app.Object, "spec")
	pkg, _ := spec["package"].(string)
	version, _ := spec["version"].(string)
	values, _ := spec["values"].(fields)
	if spec["digest"] != nil || intent.BootstrapApplication(app.GetName(), pkg) || app.GetUID() == "" || !intent.ValidApplication(app.GetName(), pkg, version) {
		return nil
	}
	release := &object{Object: fields{
		"apiVersion": "helm.toolkit.fluxcd.io/v2", "kind": "HelmRelease",
		"spec": fields{
			"interval": "10m", "releaseName": app.GetName(), "serviceAccountName": "chomage-release",
			"chart":          fields{"spec": fields{"chart": pkg, "version": version, "sourceRef": fields{"kind": "HelmRepository", "name": "chomage"}}},
			"driftDetection": fields{"mode": "enabled"}, "install": fields{"crds": "Skip"}, "upgrade": fields{"crds": "Skip"},
		},
	}}
	if values != nil {
		release.Object["spec"].(fields)["values"] = values
	}
	release.SetName(app.GetName())
	release.SetNamespace(app.GetNamespace())
	release.SetOwnerReferences([]metav1.OwnerReference{{
		APIVersion: intent.LocalAPIVersion, Kind: "Application", Name: app.GetName(), UID: app.GetUID(), Controller: new(true),
	}})
	return release
}

func (c controller) reconcile(ctx context.Context, key client.ObjectKey) error {
	app := resource("Application")
	err := c.live.Get(ctx, key, app)
	if apierrors.IsNotFound(err) {
		return nil
	} // Kubernetes collects the dependent.
	if err != nil || app.GetDeletionTimestamp() != nil {
		return err
	}
	desired := releaseFor(app)
	platform := app.GetName() == intent.PlatformName
	if desired == nil && (!platform || !platformDeclaration(app).ValidPlatform()) {
		return c.status(ctx, app, "False", "InvalidApplication")
	}
	// A valid declaration owns either one same-name workload release or none.
	// An invalid declaration is never evidence that a workload should be removed.
	current := resource("HelmRelease")
	err = c.live.Get(ctx, key, current)
	switch {
	case apierrors.IsNotFound(err) && desired == nil:
		return c.reconcileSource(ctx, key)
	case apierrors.IsNotFound(err):
		err = c.Create(ctx, desired, client.FieldOwner(intent.OperatorName))
	case err != nil:
		return err
	case current.GetDeletionTimestamp() != nil:
		return c.status(ctx, app, "Unknown", "Terminating")
	case !ownedRelease(current, app):
		return c.status(ctx, app, "False", "ReleaseNameConflict")
	case desired == nil:
		uid, rv := current.GetUID(), current.GetResourceVersion()
		if uid == "" || rv == "" || fieldAccount(current) != "chomage-release" {
			return c.status(ctx, app, "False", "ReleaseNameConflict")
		}
		err = client.IgnoreNotFound(c.Delete(ctx, current, client.Preconditions{UID: &uid, ResourceVersion: &rv}))
		if err != nil {
			return err
		}
		return c.status(ctx, app, "Unknown", "Terminating")
	case !reflect.DeepEqual(current.Object["spec"], desired.Object["spec"]):
		// Preserve Flux finalizers and use the observed resourceVersion for concurrency.
		current.Object["spec"] = desired.Object["spec"]
		err = c.Update(ctx, current, client.FieldOwner(intent.OperatorName))
	default:
		conditions, _, _ := unstructured.NestedSlice(current.Object, "status", "conditions")
		for _, item := range conditions {
			cond, _ := item.(fields)
			if cond["type"] == "Ready" && cond["observedGeneration"] == current.GetGeneration() {
				if state, _ := cond["status"].(string); state == "True" || state == "False" {
					return c.status(ctx, app, state, map[string]string{"True": "ReleaseReady", "False": "ReleaseNotReady"}[state])
				}
			}
		}
	}
	if err != nil {
		_ = c.status(ctx, app, "False", "ReleaseWriteFailed")
		return err
	}
	return c.status(ctx, app, "Unknown", "WaitingForHelm")
}

func ownedRelease(hr, app *object) bool {
	ref := metav1.GetControllerOf(hr)
	return ref != nil && ref.APIVersion == intent.LocalAPIVersion && ref.Kind == "Application" &&
		ref.Name == app.GetName() && ref.UID != "" && ref.UID == app.GetUID()
}

func fieldAccount(hr *object) string {
	s, _, _ := unstructured.NestedString(hr.Object, "spec", "serviceAccountName")
	return s
}

func platformDeclaration(app *object) intent.Application {
	spec, _ := app.Object["spec"].(fields)
	pkg, _ := spec["package"].(string)
	version, _ := spec["version"].(string)
	digest, _ := spec["digest"].(string)
	values, _ := spec["values"].(fields)
	return intent.Application{Package: pkg, Version: version, Digest: digest, Values: values}
}

// Read the source before re-reading the declaration. An informer event is
// only a hint, and a concurrent source write must invalidate this patch.
func (c controller) reconcileSource(ctx context.Context, key client.ObjectKey) error {
	source := resource("OCIRepository")
	err := c.live.Get(ctx, client.ObjectKey{Namespace: intent.OperatorNamespace, Name: intent.PlatformSource}, source)
	managed := apierrors.IsForbidden(err) || apierrors.IsNotFound(err)
	if err != nil && !managed {
		return err
	}
	app := resource("Application")
	if err := c.live.Get(ctx, key, app); err != nil {
		return client.IgnoreNotFound(err)
	}
	if app.GetDeletionTimestamp() != nil {
		return nil
	}
	a := platformDeclaration(app)
	if !a.ValidPlatform() {
		return c.status(ctx, app, "False", "InvalidApplication")
	}
	if managed || source.GetDeletionTimestamp() != nil {
		return ready(ctx, c.Client, app, "Unknown", "BootstrapManaged", "Run chomage to reconcile the platform source and permissions")
	}
	current, _, err := unstructured.NestedString(source.Object, "spec", "ref", "digest")
	if err != nil {
		return err
	}
	change, err := reconcile.DigestChange(current, a.Digest)
	if err != nil {
		return err
	}
	if change != nil {
		patch, err := json.Marshal([]fields{
			{"op": "test", "path": "/metadata/uid", "value": source.GetUID()},
			{"op": "test", "path": "/metadata/resourceVersion", "value": source.GetResourceVersion()},
			change,
		})
		if err != nil {
			return err
		}
		if err := c.Patch(ctx, source, client.RawPatch(types.JSONPatchType, patch), client.FieldOwner(intent.OperatorName)); err != nil {
			return err
		}
	}
	return ready(ctx, c.Client, app, "True", "SourceReconciled", "The source selects the declared digest. Check the platform Kustomization for rollout health")
}

func (c controller) status(ctx context.Context, app *object, state, reason string) error {
	return ready(ctx, c.Client, app, state, reason, "")
}

func ready(ctx context.Context, api client.Client, app *object, state, reason, message string) error {
	conditions, _, _ := unstructured.NestedSlice(app.Object, "status", "conditions")
	changed := metav1.Now().UTC().Format("2006-01-02T15:04:05Z")
	if len(conditions) == 1 {
		prev, _ := conditions[0].(fields)
		if prev["status"] == state {
			if prev["reason"] == reason && prev["message"] == message && prev["observedGeneration"] == app.GetGeneration() {
				return nil
			}
			if t, ok := prev["lastTransitionTime"].(string); ok {
				changed = t
			}
		}
	}
	status, _ := app.Object["status"].(fields)
	if status == nil {
		status = fields{}
		app.Object["status"] = status
	}
	status["observedGeneration"] = app.GetGeneration()
	status["conditions"] = []any{fields{
		"type": "Ready", "status": state, "reason": reason, "observedGeneration": app.GetGeneration(), "lastTransitionTime": changed, "message": message,
	}}
	return api.Status().Update(ctx, app, client.FieldOwner(intent.OperatorName))
}
