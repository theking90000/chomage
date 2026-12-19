package main

import (
	"context"
	"reflect"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/theking90000/chomage/configuration/intent"
	fluxsource "github.com/theking90000/chomage/integrations/flux/source"
)

type fields = map[string]any
type object = unstructured.Unstructured

type controller struct {
	client.Client
	// Direct reads bypass the informer snapshot on self-update.
	live client.Reader
}

func releaseFor(app metav1.Object, a intent.Application) *object {
	name := app.GetName()
	if app.GetUID() == "" || a.Digest != "" || intent.BootstrapApplication(name, a.Package) || !intent.ValidApplication(name, a.Package, a.Version) {
		return nil
	}
	release := &object{Object: fields{
		"apiVersion": "helm.toolkit.fluxcd.io/v2", "kind": "HelmRelease",
		"spec": fields{
			"interval": "10m", "releaseName": name, "serviceAccountName": "chomage-release",
			"chart":          fields{"spec": fields{"chart": a.Package, "version": a.Version, "sourceRef": fields{"kind": "HelmRepository", "name": "chomage"}}},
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

func (c controller) reconcile(ctx context.Context, key client.ObjectKey) error {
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
	if desired != nil {
		if ok, err := c.machineReady(ctx, app, declaration); !ok {
			return err
		}
	}
	// A valid declaration owns either one same-name workload release or none.
	// An invalid declaration is never evidence that a workload should be removed.
	current := resource("HelmRelease")
	err = c.live.Get(ctx, key, current)
	switch {
	case apierrors.IsNotFound(err) && desired == nil:
		return c.reconcileSource(ctx, app, declaration.Digest)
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
		if uid == "" || rv == "" || fieldAccount(current) != "chomage-release" {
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

func ownedRelease(hr, app *object) bool {
	ref := metav1.GetControllerOf(hr)
	return ref != nil && ref.APIVersion == intent.LocalAPIVersion && ref.Kind == "Application" &&
		ref.Name == app.GetName() && ref.UID != "" && ref.UID == app.GetUID()
}

func fieldAccount(hr *object) string {
	s, _, _ := unstructured.NestedString(hr.Object, "spec", "serviceAccountName")
	return s
}
