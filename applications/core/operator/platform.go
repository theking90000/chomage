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
		_ = ready(ctx, c.Client, app, "Unknown", "ClusterReadFailed", "Cannot read Cluster declarations. Retrying the platform check")
		return err
	}
	if cluster == nil {
		return ready(ctx, c.Client, app, "False", "ClusterNotReady", "Check that Flux applied exactly one active Cluster")
	}
	enabled, valid := fluxsource.Delegation(cluster.Object)
	if !valid {
		return ready(ctx, c.Client, app, "False", "InvalidCluster", "Check spec.operator.selfUpdate on Cluster/"+cluster.GetName())
	}
	source := resource("OCIRepository")
	target := client.ObjectKey{Namespace: intent.PlatformNamespace, Name: intent.PlatformSource}
	sourceErr := c.live.Get(ctx, target, source)
	switch {
	case apierrors.IsForbidden(sourceErr):
		return c.platformReadRequired(ctx, app)
	case apierrors.IsNotFound(sourceErr), source.GetDeletionTimestamp() != nil:
		return ready(ctx, c.Client, app, "False", "SourceMissing", "Run chomage to seed OCIRepository/"+target.Name)
	case sourceErr != nil:
		_ = ready(ctx, c.Client, app, "Unknown", "SourceReadFailed", "Cannot read OCIRepository/"+target.Name+". Retrying the platform check")
		return diagnostic("read-source", sourceErr)
	}
	if !fluxsource.SyncedBy(app.Object, intent.PlatformName, intent.DefaultSync) ||
		!fluxsource.SyncedBy(cluster.Object, intent.PlatformName, intent.DefaultSync) ||
		!fluxsource.SyncedBy(registry.Object, intent.PlatformName, intent.DefaultSync) || !managedSource(source) {
		return ready(ctx, c.Client, app, "False", "OwnershipConflict", "Verify Flux ownership of the Application, Cluster and Registry and bootstrap ownership of OCIRepository/"+target.Name)
	}
	if specString(source, "url") != url {
		return ready(ctx, c.Client, app, "False", "SourcePathChanged", "Run chomage to reconcile the declared package location")
	}
	change, err := fluxsource.DigestChange(sourceDigest(source), digest)
	if err != nil {
		return ready(ctx, c.Client, app, "False", "InvalidSource", "Check the digest on OCIRepository/"+target.Name+" and the declared platform pin")
	}
	if change != nil {
		if !enabled {
			return ready(ctx, c.Client, app, "False", "BootstrapRequired", "Run chomage to select the declared platform digest")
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
			_ = ready(ctx, c.Client, app, "Unknown", "SourcePatchRejected", "Rechecking the platform source after a rejected patch. Check admission if this persists")
			return diagnostic("patch-source", err)
		}
		if err != nil {
			_ = ready(ctx, c.Client, app, "Unknown", "SourceWriteUnconfirmed", "Rechecking OCIRepository/"+target.Name+" before retrying the digest update")
			return diagnostic("patch-source", err)
		}
		actual := resource("OCIRepository")
		if err := c.live.Get(ctx, target, actual); err != nil || actual.GetUID() != uid || !managedSource(actual) || sourceDigest(actual) != digest {
			_ = ready(ctx, c.Client, app, "Unknown", "SourceWriteUnconfirmed", "Rechecking OCIRepository/"+target.Name+" before retrying the digest update")
			return errors.New("platform source update unconfirmed")
		}
		source = actual
	}
	return c.platformHealth(ctx, app, source, digest)
}

func (c applicationController) platformReadRequired(ctx context.Context, app *object) error {
	return ready(ctx, c.Client, app, "False", "BootstrapRequired", "Run chomage to grant read access to platform rollout status")
}

// Both Kustomizations wait for their children. Follow the same artifact
// through schema and component delivery, even when bootstrap owns the pin.
func (c applicationController) platformHealth(ctx context.Context, app, source *object, digest string) error {
	check := func(o *object, revision string) (bool, error) {
		spec, _, _ := unstructured.NestedMap(o.Object, "spec")
		name := o.GetKind() + "/" + o.GetName()
		if !fluxsource.ReconciliationEnabled(spec) {
			return false, ready(ctx, c.Client, app, "False", "ReconciliationSuspended", "Check spec.suspend on "+name+" before resuming platform delivery")
		}
		health := fluxsource.HealthAtRevision(o.Object, revision)
		switch health {
		case fluxsource.Stalled:
			return false, ready(ctx, c.Client, app, "False", "ReconciliationStalled", "Flux stalled. Inspect conditions on "+name+" before retrying")
		case fluxsource.Failed:
			return false, ready(ctx, c.Client, app, "False", "ReconciliationFailed", "Flux will retry the failed attempt. Inspect conditions on "+name)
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
			return ready(ctx, c.Client, app, "False", "BootstrapRequired", "Run chomage to restore Kustomization/"+name)
		case err != nil:
			_ = ready(ctx, c.Client, app, "Unknown", "RolloutReadFailed", "Cannot read Kustomization/"+name+". Retrying the platform check")
			return diagnostic("read-kustomization", err)
		}
		ref, _, _ := unstructured.NestedMap(sync.Object, "spec", "sourceRef")
		wait, _, _ := unstructured.NestedBool(sync.Object, "spec", "wait")
		if sync.GetLabels()["chomage.dev/owner"] != "bootstrap" || sync.GetLabels()["chomage.dev/instance"] != source.GetLabels()["chomage.dev/instance"] ||
			ref["kind"] != "OCIRepository" || ref["name"] != intent.PlatformSource || ref["namespace"] != nil || !wait {
			return ready(ctx, c.Client, app, "False", "OwnershipConflict", "Check bootstrap ownership, source and health checks on Kustomization/"+name)
		}
		if ok, err := check(sync, revision); !ok {
			return err
		}
	}
	return c.status(ctx, app, "Reconciled")
}

func (c applicationController) awaitDelegation(ctx context.Context, app *object) error {
	return ready(ctx, c.Client, app, "False", "AwaitingDelegation", "Run chomage to verify the self-update grant and admission policy")
}

func managedSource(source client.Object) bool {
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
	const syncName = "Kustomization/" + intent.PlatformName
	wait := func() (bool, error) {
		return false, ready(ctx, c.Client, app, "Unknown", "WaitingForGit", "Waiting for "+syncName+" to finish applying a consistent set of declarations")
	}
	key := client.ObjectKey{Namespace: intent.DefaultSync, Name: intent.PlatformName}
	readFailed := func(err error) error {
		if apierrors.IsForbidden(err) {
			return c.awaitDelegation(ctx, app)
		}
		if apierrors.IsNotFound(err) {
			return ready(ctx, c.Client, app, "False", "BootstrapRequired", "Run chomage to restore "+syncName)
		}
		_ = ready(ctx, c.Client, app, "Unknown", "GitReadFailed", "Cannot read "+syncName+". Retrying the Git sync check")
		return diagnostic("read-kustomization", err)
	}
	before := resource("Kustomization")
	if err := c.live.Get(ctx, key, before); err != nil {
		return false, readFailed(err)
	}
	spec, _ := before.Object["spec"].(fields)
	ref, _ := spec["sourceRef"].(fields)
	if before.GetDeletionTimestamp() != nil {
		return false, ready(ctx, c.Client, app, "False", "BootstrapRequired", syncName+" is terminating. Run chomage to restore it")
	}
	if before.GetResourceVersion() == "" || before.GetLabels()["chomage.dev/owner"] != "bootstrap" || before.GetLabels()["chomage.dev/instance"] != instance ||
		ref["kind"] != "GitRepository" || ref["name"] != intent.PlatformName || ref["namespace"] != nil || spec["targetNamespace"] != app.GetNamespace() {
		return false, ready(ctx, c.Client, app, "False", "OwnershipConflict", "Verify bootstrap ownership, source and target namespace of "+syncName)
	}
	if !fluxsource.ReconciliationEnabled(spec) {
		return false, ready(ctx, c.Client, app, "False", "GitSyncSuspended", "Check spec.suspend on "+syncName+" before resuming Git sync")
	}
	switch fluxsource.Health(before.Object) {
	case fluxsource.Stalled:
		return false, ready(ctx, c.Client, app, "False", "GitSyncStalled", "Git sync stalled. Inspect conditions on "+syncName+" before retrying")
	case fluxsource.Failed:
		return false, ready(ctx, c.Client, app, "False", "GitSyncFailed", "Flux will retry the failed Git sync. Inspect conditions on "+syncName)
	case fluxsource.Ready:
		attempted, _, _ := unstructured.NestedString(before.Object, "status", "lastAttemptedRevision")
		if !fluxsource.RevisionMatches(before.Object, "Kustomization", attempted) {
			return wait()
		}
	default:
		return wait()
	}
	latest := resource("Application")
	if err := c.live.Get(ctx, client.ObjectKeyFromObject(app), latest); err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		_ = ready(ctx, c.Client, app, "Unknown", "ApplicationReadFailed", "Cannot recheck the platform declaration. Retrying the Git sync check")
		return false, diagnostic("read-application", err)
	}
	currentRegistry := resource("Registry")
	if err := c.live.Get(ctx, client.ObjectKeyFromObject(registry), currentRegistry); err != nil {
		if apierrors.IsNotFound(err) {
			return false, c.status(ctx, app, "RegistryNotFound")
		}
		_ = c.status(ctx, app, "RegistryReadFailed")
		return false, diagnostic("read-registry", err)
	}
	if registry.GetUID() != currentRegistry.GetUID() || registry.GetResourceVersion() != currentRegistry.GetResourceVersion() {
		return wait()
	}
	current, err := instanceCluster(ctx, c.live, app.GetNamespace())
	if err != nil {
		_ = ready(ctx, c.Client, app, "Unknown", "ClusterReadFailed", "Cannot read Cluster declarations. Retrying the platform check")
		return false, err
	}
	if current == nil || current.GetUID() != cluster.GetUID() || current.GetResourceVersion() != cluster.GetResourceVersion() ||
		latest.GetUID() != app.GetUID() || latest.GetResourceVersion() != app.GetResourceVersion() {
		return wait()
	}
	after := resource("Kustomization")
	if err := c.live.Get(ctx, key, after); err != nil {
		return false, readFailed(err)
	}
	if after.GetUID() != before.GetUID() || after.GetResourceVersion() != before.GetResourceVersion() {
		return wait()
	}
	return true, nil
}
