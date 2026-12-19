package main

import (
	"context"
	"encoding/json"
	"reflect"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"

	"github.com/theking90000/chomage/applications/operator/reconcile"
	"github.com/theking90000/chomage/configuration/intent"
)

type fields = map[string]any
type object = unstructured.Unstructured

func releaseFor(app *object) *object {
	spec, _, _ := unstructured.NestedMap(app.Object, "spec")
	pkg, _ := spec["package"].(string)
	version, _ := spec["version"].(string)
	values, _ := spec["values"].(fields)
	if intent.BootstrapApplication(app.GetName(), pkg) || app.GetUID() == "" || !intent.ValidApplication(app.GetName(), pkg, version) {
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

func (c controller) reconcile(ctx context.Context, name string) error {
	app, err := c.apps.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	} // Kubernetes collects the dependent.
	if err != nil || app.GetDeletionTimestamp() != nil {
		return err
	}
	if name == intent.OperatorName {
		return c.reconcileImage(ctx, app)
	}
	desired := releaseFor(app)
	if desired == nil {
		return c.status(ctx, app, "False", "InvalidApplication")
	}
	current, err := c.helm.Get(ctx, name, metav1.GetOptions{})
	switch {
	case apierrors.IsNotFound(err):
		_, err = c.helm.Create(ctx, desired, metav1.CreateOptions{FieldManager: "chomage-operator"})
	case err != nil:
		return err
	case current.GetDeletionTimestamp() != nil:
		return c.status(ctx, app, "Unknown", "Terminating")
	case !metav1.IsControlledBy(current, app):
		return c.status(ctx, app, "False", "ReleaseNameConflict")
	case !reflect.DeepEqual(current.Object["spec"], desired.Object["spec"]):
		// Preserve Flux finalizers and use the observed resourceVersion for concurrency.
		current.Object["spec"] = desired.Object["spec"]
		_, err = c.helm.Update(ctx, current, metav1.UpdateOptions{FieldManager: "chomage-operator"})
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

// Bootstrap grants access to exactly one existing release. No create,
// adoption, status write or fallback to the ordinary Application path.
func (c controller) reconcileImage(ctx context.Context, app *object) error {
	spec, _ := app.Object["spec"].(fields)
	pkg, _ := spec["package"].(string)
	version, _ := spec["version"].(string)
	values, _ := spec["values"].(fields)
	digest := (intent.Application{Package: pkg, Version: version, Values: values}).OperatorDigest()
	if digest == "" {
		return nil
	}
	hr, err := c.system.Get(ctx, intent.OperatorName, metav1.GetOptions{})
	if apierrors.IsForbidden(err) || apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil || hr.GetDeletionTimestamp() != nil {
		return err
	}
	current, _, err := unstructured.NestedString(hr.Object, "spec", "values", "image", "digest")
	if err != nil {
		return err
	}
	change, err := reconcile.ImageChange(current, digest)
	if err != nil || change == nil {
		return err
	}
	patch, err := json.Marshal([]fields{
		{"op": "test", "path": "/metadata/uid", "value": hr.GetUID()},
		{"op": "test", "path": "/metadata/resourceVersion", "value": hr.GetResourceVersion()},
		change,
	})
	if err != nil {
		return err
	}
	_, err = c.system.Patch(ctx, intent.OperatorName, types.JSONPatchType, patch, metav1.PatchOptions{FieldManager: "chomage-operator"})
	return err
}

func (c controller) status(ctx context.Context, app *object, state, reason string) error {
	conditions, _, _ := unstructured.NestedSlice(app.Object, "status", "conditions")
	changed := metav1.Now().UTC().Format("2006-01-02T15:04:05Z")
	if len(conditions) == 1 {
		prev, _ := conditions[0].(fields)
		if prev["status"] == state {
			if prev["reason"] == reason && prev["observedGeneration"] == app.GetGeneration() {
				return nil
			}
			if t, ok := prev["lastTransitionTime"].(string); ok {
				changed = t
			}
		}
	}
	app.Object["status"] = fields{"observedGeneration": app.GetGeneration(), "conditions": []any{fields{
		"type": "Ready", "status": state, "reason": reason, "observedGeneration": app.GetGeneration(), "lastTransitionTime": changed, "message": "",
	}}}
	_, err := c.apps.UpdateStatus(ctx, app, metav1.UpdateOptions{FieldManager: "chomage-operator"})
	return err
}
