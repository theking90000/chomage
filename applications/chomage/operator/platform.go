package main

import (
	"context"
	"encoding/json"
	"errors"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/theking90000/chomage/configuration/intent"
	fluxsource "github.com/theking90000/chomage/integrations/flux/source"
)

func (c applicationController) reconcileSource(ctx context.Context, app, registry *object, url, digest string) error {
	cluster, err := instanceCluster(ctx, c.live, app.GetNamespace())
	if err != nil {
		_ = c.status(ctx, app, "Unknown", "ClusterReadFailed")
		return err
	}
	if cluster == nil {
		return ready(ctx, c.Client, app, "Unknown", "ClusterNotReady", "Expected one active Cluster in the workload namespace")
	}
	enabled, valid := fluxsource.Delegation(cluster.Object)
	if !valid {
		return c.status(ctx, app, "False", "InvalidCluster")
	}
	source := resource("OCIRepository")
	target := client.ObjectKey{Namespace: intent.PlatformNamespace, Name: intent.PlatformSource}
	sourceErr := c.live.Get(ctx, target, source)
	switch {
	case apierrors.IsForbidden(sourceErr):
		return c.platformReadRequired(ctx, app)
	case apierrors.IsNotFound(sourceErr), source.GetDeletionTimestamp() != nil:
		return ready(ctx, c.Client, app, "Unknown", "SourceMissing", "Run chomage to seed the platform source")
	case sourceErr != nil:
		_ = c.status(ctx, app, "Unknown", "SourceReadFailed")
		return diagnostic("read-source", sourceErr)
	}
	if !fluxsource.SyncedBy(app.Object, intent.PlatformName, intent.DefaultSync) ||
		!fluxsource.SyncedBy(cluster.Object, intent.PlatformName, intent.DefaultSync) ||
		!fluxsource.SyncedBy(registry.Object, intent.PlatformName, intent.DefaultSync) || !managedSource(source) {
		return c.status(ctx, app, "False", "OwnershipConflict")
	}
	if specString(source, "url") != url {
		return ready(ctx, c.Client, app, "Unknown", "SourcePathChanged", "Run chomage to reconcile the declared package location")
	}
	change, err := fluxsource.DigestChange(sourceDigest(source), digest)
	if err != nil {
		return c.status(ctx, app, "False", "InvalidSource")
	}
	if change != nil {
		if !enabled {
			return ready(ctx, c.Client, app, "Unknown", "BootstrapRequired", "Run chomage to select the declared platform digest")
		}
		if ok, err := c.stableDeclarations(ctx, app, cluster, registry, source.GetLabels()["chomage.dev/instance"]); !ok {
			return err
		}
		uid := source.GetUID()
		patch, err := json.Marshal([]fields{
			{"op": "test", "path": "/metadata/uid", "value": uid},
			{"op": "test", "path": "/metadata/resourceVersion", "value": source.GetResourceVersion()},
			change,
		})
		if err != nil {
			return err
		}
		err = c.Patch(ctx, source, client.RawPatch(types.JSONPatchType, patch), client.FieldOwner(intent.OperatorName))
		if apierrors.IsForbidden(err) {
			return c.awaitDelegation(ctx, app)
		}
		if apierrors.IsInvalid(err) {
			// A failed JSON Patch test and admission denial can both
			// return 422. Reobserve on retry instead of replaying.
			_ = c.status(ctx, app, "Unknown", "SourcePatchRejected")
			return diagnostic("patch-source", err)
		}
		if err != nil {
			_ = c.status(ctx, app, "Unknown", "SourceWriteUnconfirmed")
			return diagnostic("patch-source", err)
		}
		actual := resource("OCIRepository")
		if err := c.live.Get(ctx, target, actual); err != nil || actual.GetUID() != uid || !managedSource(actual) || sourceDigest(actual) != digest {
			_ = c.status(ctx, app, "Unknown", "SourceWriteUnconfirmed")
			return errors.New("platform source update unconfirmed")
		}
		source = actual
	}
	return c.platformHealth(ctx, app, source, digest)
}

func (c applicationController) platformReadRequired(ctx context.Context, app *object) error {
	return ready(ctx, c.Client, app, "Unknown", "BootstrapRequired", "Run chomage to grant read access to platform rollout status")
}

// Both Kustomizations wait for their children. Follow the same artifact
// through schema and component delivery, even when bootstrap owns the pin.
func (c applicationController) platformHealth(ctx context.Context, app, source *object, digest string) error {
	check := func(o *object, revision string) (bool, error) {
		spec, _, _ := unstructured.NestedMap(o.Object, "spec")
		name := o.GetKind() + "/" + o.GetName()
		if !fluxsource.ReconciliationEnabled(spec) {
			return false, ready(ctx, c.Client, app, "Unknown", "BootstrapRequired", "Check suspended "+name)
		}
		health := fluxsource.HealthAtRevision(o.Object, revision)
		if health == fluxsource.Failed || health == fluxsource.Stalled {
			return false, ready(ctx, c.Client, app, "False", "ReconciliationFailed", "Inspect Flux conditions on "+name)
		}
		if health != fluxsource.Ready || !fluxsource.RevisionMatches(o.Object, o.GetKind(), revision) {
			return false, ready(ctx, c.Client, app, "Unknown", "Progressing", "Waiting for "+name+" at the declared bundle revision")
		}
		return true, nil
	}
	if ok, err := check(source, digest); !ok {
		return err
	}
	revision, _, _ := unstructured.NestedString(source.Object, "status", "artifact", "revision")
	for _, name := range []string{intent.CRDSource, intent.PlatformSource} {
		sync := resource("Kustomization")
		err := c.live.Get(ctx, client.ObjectKey{Namespace: intent.PlatformNamespace, Name: name}, sync)
		switch {
		case apierrors.IsForbidden(err):
			return c.platformReadRequired(ctx, app)
		case apierrors.IsNotFound(err), sync.GetDeletionTimestamp() != nil:
			return ready(ctx, c.Client, app, "Unknown", "BootstrapRequired", "Run chomage to restore Kustomization/"+name)
		case err != nil:
			_ = c.status(ctx, app, "Unknown", "RolloutReadFailed")
			return diagnostic("read-kustomization", err)
		}
		ref, _, _ := unstructured.NestedMap(sync.Object, "spec", "sourceRef")
		wait, _, _ := unstructured.NestedBool(sync.Object, "spec", "wait")
		if sync.GetLabels()["chomage.dev/owner"] != "bootstrap" || sync.GetLabels()["chomage.dev/instance"] != source.GetLabels()["chomage.dev/instance"] ||
			ref["kind"] != "OCIRepository" || ref["name"] != intent.PlatformSource || ref["namespace"] != nil || !wait {
			return c.status(ctx, app, "False", "OwnershipConflict")
		}
		if ok, err := check(sync, revision); !ok {
			return err
		}
	}
	return ready(ctx, c.Client, app, "True", "Reconciled", "Flux applied the declared bundle and verified platform health")
}

func (c applicationController) awaitDelegation(ctx context.Context, app *object) error {
	return ready(ctx, c.Client, app, "Unknown", "AwaitingDelegation", "Run chomage to verify the self-update grant and admission policy")
}

func managedSource(source *object) bool {
	labels := source.GetLabels()
	return source.GetUID() != "" && source.GetResourceVersion() != "" && source.GetDeletionTimestamp() == nil &&
		labels["chomage.dev/owner"] == "bootstrap" && intent.UUID(labels["chomage.dev/instance"])
}

func sourceDigest(source *object) string {
	ref, _, _ := unstructured.NestedMap(source.Object, "spec", "ref")
	if len(ref) != 1 {
		return ""
	}
	digest, _ := ref["digest"].(string)
	return digest
}

// Flux marks the instance sync Reconciling before applying any object. Fence
// fresh reads of BOTH declarations with the same completed sync, so neither
// apply order can pair a new digest with the old delegation. There is no
// cross-object transaction with the final source patch.
func (c applicationController) stableDeclarations(ctx context.Context, app, cluster, registry *object, instance string) (bool, error) {
	wait := func() (bool, error) {
		return false, c.status(ctx, app, "Unknown", "WaitingForGit")
	}
	key := client.ObjectKey{Namespace: intent.DefaultSync, Name: intent.PlatformName}
	before := resource("Kustomization")
	if err := c.live.Get(ctx, key, before); err != nil {
		if apierrors.IsForbidden(err) {
			return false, c.awaitDelegation(ctx, app)
		}
		if apierrors.IsNotFound(err) {
			return wait()
		}
		_ = c.status(ctx, app, "Unknown", "GitReadFailed")
		return false, diagnostic("read-kustomization", err)
	}
	if !completedSync(before, app.GetNamespace(), instance) {
		return wait()
	}
	latest := resource("Application")
	if err := c.live.Get(ctx, client.ObjectKeyFromObject(app), latest); err != nil {
		return false, diagnostic("read-application", client.IgnoreNotFound(err))
	}
	currentRegistry := resource("Registry")
	if err := c.live.Get(ctx, client.ObjectKeyFromObject(registry), currentRegistry); err != nil {
		return false, diagnostic("read-registry", client.IgnoreNotFound(err))
	}
	if registry.GetUID() != currentRegistry.GetUID() || registry.GetResourceVersion() != currentRegistry.GetResourceVersion() {
		return wait()
	}
	current, err := instanceCluster(ctx, c.live, app.GetNamespace())
	if err != nil {
		_ = c.status(ctx, app, "Unknown", "ClusterReadFailed")
		return false, err
	}
	if current == nil || current.GetUID() != cluster.GetUID() || current.GetResourceVersion() != cluster.GetResourceVersion() ||
		latest.GetUID() != app.GetUID() || latest.GetResourceVersion() != app.GetResourceVersion() {
		return wait()
	}
	after := resource("Kustomization")
	if err := c.live.Get(ctx, key, after); err != nil {
		_ = c.status(ctx, app, "Unknown", "GitReadFailed")
		return false, diagnostic("read-kustomization", err)
	}
	if after.GetUID() != before.GetUID() || after.GetResourceVersion() != before.GetResourceVersion() {
		return wait()
	}
	return true, nil
}

func completedSync(sync *object, workload, instance string) bool {
	ref, _, _ := unstructured.NestedMap(sync.Object, "spec", "sourceRef")
	applied, _, _ := unstructured.NestedString(sync.Object, "status", "lastAppliedRevision")
	attempted, _, _ := unstructured.NestedString(sync.Object, "status", "lastAttemptedRevision")
	suspended, _, err := unstructured.NestedBool(sync.Object, "spec", "suspend")
	return err == nil && !suspended && sync.GetDeletionTimestamp() == nil && sync.GetResourceVersion() != "" &&
		sync.GetLabels()["chomage.dev/owner"] == "bootstrap" && sync.GetLabels()["chomage.dev/instance"] == instance &&
		ref["kind"] == "GitRepository" && ref["name"] == intent.PlatformName && ref["namespace"] == nil &&
		specString(sync, "targetNamespace") == workload && applied != "" && applied == attempted && fluxsource.Health(sync.Object) == fluxsource.Ready
}
