package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/go-logr/logr"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/core/definitions"
	"github.com/theking90000/chomage/integrations/flux/source"
	"github.com/theking90000/chomage/integrations/kubernetes/controller"
)

const testApplicationUID = "11223344-5566-7788-9900-aabbccddeeff"

func TestRetryDiagnostics(t *testing.T) {
	app := controller.Resource("Application")
	app.SetName("web")
	app.SetNamespace("apps")
	app.SetUID(testApplicationUID)
	app.SetLabels(map[string]string{"kustomize.toolkit.fluxcd.io/name": coreapi.PlatformName, "kustomize.toolkit.fluxcd.io/namespace": coreapi.DefaultSync})
	app.SetGeneration(1)
	app.Object["spec"] = fields{"package": fields{"registry": "packages", "name": "charts/http"}, "version": "1.0.0"}
	var readErr error
	api := fake.NewClientBuilder().WithStatusSubresource(app).WithObjects(app, applicationPackage(app), packageRegistry(app), applicationInstaller(app), applicationApproval(app)).WithInterceptorFuncs(interceptor.Funcs{
		Get: func(ctx context.Context, cl client.WithWatch, key client.ObjectKey, o client.Object, opts ...client.GetOption) error {
			if readErr != nil && o.GetObjectKind().GroupVersionKind().Kind == "HelmRelease" {
				return readErr
			}
			return cl.Get(ctx, key, o, opts...)
		},
		SubResourceUpdate: func(context.Context, client.Client, string, client.Object, ...client.SubResourceUpdateOption) error {
			return &apierrors.StatusError{ErrStatus: metav1.Status{Reason: metav1.StatusReasonForbidden, Message: "raw-response"}}
		},
	}).Build()
	c := applicationController{Client: api, live: api}
	key := client.ObjectKeyFromObject(app)
	check := func(operation, reason string) {
		t.Helper()
		result, err := c.Reconcile(t.Context(), ctrl.Request{NamespacedName: key})
		if err == nil || !result.IsZero() || strings.Contains(err.Error(), "raw-") {
			t.Fatal("expected a sanitized error for queue backoff")
		}
		var log strings.Builder
		logr.FromSlogHandler(slog.NewTextHandler(&log, nil)).Error(err, "Reconciler error")
		got := log.String()
		if strings.Contains(got, "raw-") || !strings.Contains(got, "err.operation="+operation) || !strings.Contains(got, "err.reason="+reason) {
			t.Fatalf("expected safe retry diagnostics for %s (%s)", operation, reason)
		}
	}
	check("update-status", "Forbidden")
	if err := api.Get(t.Context(), key, controller.Resource("HelmRelease")); err != nil {
		t.Fatal(err)
	}
	// A failed best-effort status write must not mask the release read error.
	readErr = &apierrors.StatusError{ErrStatus: metav1.Status{Reason: "raw-reason", Message: "raw-response"}}
	check("read-helmrelease", "Unknown")
}

func packageRegistry(app *object) *object {
	r := controller.Resource("Registry")
	r.SetName("packages")
	r.SetNamespace(app.GetNamespace())
	r.SetUID("3503924c-5577-4133-9ca1-939a2263ebea")
	r.SetGeneration(1)
	r.Object["status"] = fields{"observedGeneration": int64(1), "conditions": []any{fields{
		"type": "Ready", "status": "True", "observedGeneration": int64(1), "reason": "RegistryApproved",
	}}}
	r.SetLabels(app.GetLabels())
	r.Object["spec"] = fields{"repository": "registry.example.org/team"}
	return r
}

func applicationInstaller(app *object) *object {
	sa := controller.Resource("ServiceAccount")
	a := source.Application(app.Object)
	sa.SetName(a.WorkloadNamespace(app.GetName()))
	sa.SetNamespace(app.GetNamespace())
	sa.SetUID("installer")
	sa.Object["automountServiceAccountToken"] = false
	labels := applicationApproval(app).Labels
	labels["chomage.dev/owner"] = coreapi.WorkloadOwner
	if a.Namespace == coreapi.IsolatedNamespace {
		labels[coreapi.ApplicationUIDLabel] = string(app.GetUID())
	}
	sa.SetLabels(labels)
	return sa
}

var resolvedDigest = "sha256:" + strings.Repeat("b", 64)

func applicationPackage(app *object) *object {
	a := source.Application(app.Object)
	pkg := controller.Resource("OCIRepository")
	pkg.SetNamespace(app.GetNamespace())
	pkg.SetName(definitions.PackageName(app.GetName()))
	pkg.SetGeneration(1)
	pkg.SetLabels(map[string]string{coreapi.RegistryLabel: "packages", coreapi.ApplicationLabel: app.GetName(), coreapi.ApplicationUIDLabel: string(app.GetUID()), "chomage.dev/instance": testApplicationUID})
	pkg.SetOwnerReferences([]metav1.OwnerReference{{APIVersion: app.GetAPIVersion(), Kind: "Application", Name: app.GetName(), UID: app.GetUID(), Controller: new(true)}})
	pkg.Object["spec"] = definitions.PackageSource(a, coreapi.Registry{}, "registry.example.org/team/charts/http")
	pkg.Object["status"] = fields{"observedGeneration": int64(1), "conditions": []any{fields{"type": "Ready", "status": "True", "observedGeneration": int64(1)}}, "artifact": fields{"revision": a.Version + "@" + resolvedDigest}}
	return pkg
}

func applicationApproval(app *object) *core.ConfigMap {
	approval := &core.ConfigMap{Data: map[string]string{"packages": "registry.example.org/team", "packages.credential": ""}}
	approval.Name, approval.Namespace, approval.UID = coreapi.RegistryApprovals, app.GetNamespace(), testApplicationUID
	approval.Labels = map[string]string{"chomage.dev/owner": "bootstrap", "chomage.dev/instance": testApplicationUID}
	return approval
}

func TestPlatformNameReserved(t *testing.T) {
	for _, name := range []string{"chomage-operator", coreapi.PlatformName, "chomage-crds", "chomage-editor"} {
		app := &metav1.ObjectMeta{Name: name, UID: testApplicationUID}
		valid := ordinaryApplication(app, coreapi.Application{Package: coreapi.Package{Registry: "packages", Name: "charts/http"}, Version: "1.0.0"})
		if valid == (name == coreapi.PlatformName) {
			t.Fatal("unexpected application reservation", name)
		}
	}
}

func TestApplication(t *testing.T) {
	ctx := t.Context()
	app := &object{Object: fields{
		"apiVersion": "chomage.dev/v1", "kind": "Application",
		"metadata": fields{"name": "web", "namespace": "apps", "uid": testApplicationUID, "generation": int64(1)},
		"spec":     fields{"package": fields{"registry": "packages", "name": "charts/http"}, "version": "1.0.0", "values": fields{"replicas": int64(2)}, "namespace": coreapi.IsolatedNamespace, "serviceAccountName": "other", "kubeConfig": fields{}},
	}}
	app.SetLabels(map[string]string{"kustomize.toolkit.fluxcd.io/name": coreapi.PlatformName, "kustomize.toolkit.fluxcd.io/namespace": coreapi.DefaultSync})
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	api := fake.NewClientBuilder().WithStatusSubresource(controller.Resource("Application")).WithObjects(app, applicationPackage(app), packageRegistry(app), applicationApproval(app)).Build()
	c := applicationController{Client: api, live: api}
	key := client.ObjectKeyFromObject(app)
	req := ctrl.Request{NamespacedName: key}
	reconcile := func() { t.Helper(); _, err := c.Reconcile(ctx, req); check(err) }
	get := func() *object {
		t.Helper()
		h := controller.Resource("HelmRelease")
		check(api.Get(ctx, key, h))
		return h
	}
	readApp := func() *object {
		t.Helper()
		a := controller.Resource("Application")
		check(api.Get(ctx, key, a))
		return a
	}
	reason := func() string {
		a := readApp()
		v, _, _ := unstructured.NestedSlice(a.Object, "status", "conditions")
		return v[0].(fields)["reason"].(string)
	}
	result, err := c.Reconcile(ctx, req)
	check(err)
	if reason() != "WaitingForInstaller" || result.RequeueAfter <= 0 || !apierrors.IsNotFound(api.Get(ctx, key, controller.Resource("HelmRelease"))) {
		t.Fatal("created a release before provisioning")
	}
	installer := applicationInstaller(app)
	labels := installer.GetLabels()
	installer.SetLabels(nil)
	check(api.Create(ctx, installer))
	reconcile()
	if reason() != "InstallerOwnershipConflict" || !apierrors.IsNotFound(api.Get(ctx, key, controller.Resource("HelmRelease"))) {
		t.Fatal("used an unowned installer")
	}
	labels[coreapi.ApplicationUIDLabel] = "30384f4d-bd1f-46a9-9b06-128ec2fae63d"
	installer.SetLabels(labels)
	check(api.Update(ctx, installer))
	reconcile()
	if reason() != "WaitingForInstaller" || !apierrors.IsNotFound(api.Get(ctx, key, controller.Resource("HelmRelease"))) {
		t.Fatal("used the installer of a previous Application")
	}
	installer.SetLabels(applicationInstaller(app).GetLabels())
	check(api.Update(ctx, installer))
	reconcile()
	h := get()
	spec := h.Object["spec"].(fields)
	chart := spec["chart"].(fields)["spec"].(fields)
	target := coreapi.ApplicationNamespace(key.Name)
	if !metav1.IsControlledBy(h, app) || spec["serviceAccountName"] != target ||
		spec["targetNamespace"] != target || spec["storageNamespace"] != target || spec["kubeConfig"] != nil ||
		spec["values"].(fields)["replicas"] != int64(2) || spec["chart"].(fields)["kind"] != "OCIRepository" || chart["url"] != "oci://registry.example.org/team/charts/http" || chart["ref"].(fields)["digest"] != resolvedDigest || chart["secretRef"] != nil {
		t.Fatal("incorrect release")
	}
	patches := spec["postRenderers"].([]any)[0].(fields)["kustomize"].(fields)["patches"].([]any)
	kinds := map[string]bool{"Deployment": true, "StatefulSet": true, "DaemonSet": true}
	for _, p := range patches {
		kind := p.(fields)["target"].(fields)["kind"].(string)
		var patch []fields
		if !kinds[kind] || json.Unmarshal([]byte(p.(fields)["patch"].(string)), &patch) != nil || len(patch) != 2 ||
			patch[0]["path"] != "/spec/template/spec/serviceAccountName" || patch[0]["value"] != coreapi.ApplicationAccount(testApplicationUID) ||
			patch[1]["path"] != "/spec/template/spec/automountServiceAccountToken" || patch[1]["value"] != false {
			t.Fatal("invalid workload identity patch", kind)
		}
		delete(kinds, kind)
	}
	if len(kinds) != 0 {
		t.Fatal("missing workload identity patch")
	}
	if reason() != "WaitingForHelm" {
		t.Fatal("optimistic readiness")
	}
	h.SetGeneration(2)
	ready := fields{"type": "Ready", "status": "True", "observedGeneration": int64(2)}
	for _, tc := range []struct {
		observed   int64
		conditions []any
		want       string
	}{
		{2, []any{fields{"type": "Ready", "status": "True", "observedGeneration": int64(1)}}, "WaitingForHelm"},
		{1, []any{ready}, "WaitingForHelm"},
		{2, []any{ready, ready}, "WaitingForHelm"},
		{2, []any{ready, fields{"type": "Reconciling", "status": "True", "observedGeneration": int64(2)}}, "WaitingForHelm"},
		{2, []any{fields{"type": "Stalled", "status": "True", "observedGeneration": int64(2)}}, "ReleaseStalled"},
		{-1, []any{fields{"type": "Ready", "status": "False", "observedGeneration": int64(2), "reason": "InstallFailed"}, fields{"type": "Reconciling", "status": "True", "observedGeneration": int64(2)}}, "ReleaseNotReady"},
		{2, []any{ready}, "WaitingForDefinitions"},
	} {
		h.Object["status"] = fields{"lastAttemptedRevisionDigest": resolvedDigest, "observedGeneration": tc.observed, "conditions": tc.conditions}
		check(api.Update(ctx, h))
		reconcile()
		if got := reason(); got != tc.want {
			t.Fatalf("release status %v, got %s, want %s", h.Object["status"], got, tc.want)
		}
	}
	// Keep the same version but select a specific build. Flux readiness
	// alone does not establish that it deployed the requested digest.
	digest := "sha256:" + strings.Repeat("a", 64)
	updated := readApp()
	updated.Object["spec"].(fields)["digest"] = digest
	check(api.Update(ctx, updated))
	reconcile()
	if reason() != "WaitingForPackage" {
		t.Fatal("used stale manifest")
	}
	pkg := controller.Resource("OCIRepository")
	check(api.Get(ctx, client.ObjectKeyFromObject(applicationPackage(app)), pkg))
	pkg.Object["status"].(fields)["artifact"] = fields{"revision": digest}
	check(api.Update(ctx, pkg))
	reconcile()
	h = get()
	ref := h.Object["spec"].(fields)["chart"].(fields)["spec"].(fields)["ref"].(fields)
	if len(ref) != 1 || ref["digest"] != digest {
		t.Fatal("wrong chart pin")
	}
	reconcile()
	if reason() != "WaitingForHelm" {
		t.Fatal("missing digest reported ready")
	}
	h.Object["status"].(fields)["lastAttemptedRevisionDigest"] = digest
	check(api.Update(ctx, h))
	reconcile()
	if reason() != "WaitingForDefinitions" {
		t.Fatal("definitions did not gate release readiness")
	}
	markDefinitionsReady(t, api, app, digest)
	reconcile()
	if reason() != "ReleaseReady" {
		t.Fatal("matching pin did not converge")
	}
	rev, hrRev := readApp().GetResourceVersion(), get().GetResourceVersion()
	reconcile()
	if rev != readApp().GetResourceVersion() || hrRev != get().GetResourceVersion() {
		t.Fatal("unnecessary write")
	}
	unreadable := "Registry"
	c.live = interceptor.NewClient(api, interceptor.Funcs{
		Get: func(ctx context.Context, cl client.WithWatch, key client.ObjectKey, o client.Object, opts ...client.GetOption) error {
			if o.GetObjectKind().GroupVersionKind().Kind == unreadable {
				return context.DeadlineExceeded
			}
			return cl.Get(ctx, key, o, opts...)
		},
	})
	if _, err := c.Reconcile(ctx, req); err == nil || reason() != "RegistryReadFailed" || source.Health(readApp().Object) != source.Unknown {
		t.Fatal("unreadable registry left prior success visible")
	}
	unreadable = "HelmRelease"
	if _, err := c.Reconcile(ctx, req); err == nil || reason() != "ReleaseReadFailed" {
		t.Fatal("unavailable release still reported ready")
	}
	c.live = api
	h = get()
	spec = h.Object["spec"].(fields)
	for _, field := range []string{"targetNamespace", "storageNamespace", "serviceAccountName"} {
		spec[field] = "other"
		check(api.Update(ctx, h))
		reconcile()
		if reason() != "ReleasePlacementConflict" || get().GetResourceVersion() != h.GetResourceVersion() {
			t.Fatal("moved release", field)
		}
		spec[field] = target
	}
	spec["interval"] = "1m"
	check(api.Update(ctx, h))
	c.Client = interceptor.NewClient(api, interceptor.Funcs{
		Update: func(ctx context.Context, cl client.WithWatch, o client.Object, opts ...client.UpdateOption) error {
			check(cl.Update(ctx, o, opts...))
			return context.DeadlineExceeded
		},
	})
	if _, err := c.Reconcile(ctx, req); err == nil || reason() != "ReleaseWriteUnconfirmed" {
		t.Fatal("lost response treated as a rejected write")
	}
	reconcile()
	c.Client = api
	if get().Object["spec"].(fields)["interval"] != "10m" {
		t.Fatal("drift survived")
	}
	h = get()
	h.SetOwnerReferences(nil)
	h.Object["spec"].(fields)["serviceAccountName"] = "other"
	check(api.Update(ctx, h))
	reconcile()
	if reason() != "ReleaseNameConflict" || get().Object["spec"].(fields)["serviceAccountName"] != "other" {
		t.Fatal("adopted foreign release")
	}
	check(api.Delete(ctx, readApp()))
	if result, err := c.Reconcile(ctx, req); err != nil || !result.IsZero() {
		t.Fatal("rescheduled deleted Application", result, err)
	}
}

func platformInputs(app, source *object) (*object, *object) {
	labels := map[string]string{"kustomize.toolkit.fluxcd.io/name": "chomage", "kustomize.toolkit.fluxcd.io/namespace": coreapi.DefaultSync}
	app.SetLabels(labels)
	source.Object["spec"].(fields)["url"] = "oci://registry.example.org/team/releases/chomage"
	source.SetLabels(map[string]string{"chomage.dev/owner": "bootstrap", "chomage.dev/instance": "11223344-5566-7788-9900-aabbccddeeff"})
	cluster := controller.Resource("Cluster")
	cluster.SetName("workshop")
	cluster.SetNamespace(app.GetNamespace())
	cluster.SetUID("cluster")
	cluster.SetLabels(labels)
	cluster.Object["spec"] = fields{"operator": fields{"selfUpdate": true}}
	sync := controller.Resource("Kustomization")
	sync.SetName("chomage")
	sync.SetNamespace(coreapi.DefaultSync)
	sync.SetGeneration(2)
	sync.SetLabels(source.GetLabels())
	sync.Object["spec"] = fields{"targetNamespace": app.GetNamespace(), "sourceRef": fields{"kind": "GitRepository", "name": "chomage"}}
	sync.Object["status"] = fields{"observedGeneration": int64(2), "lastAppliedRevision": "main@sha1:abc", "lastAttemptedRevision": "main@sha1:abc",
		"conditions": []any{fields{"type": "Ready", "status": "True", "observedGeneration": int64(2)}}}
	return cluster, sync
}

func appReason(t *testing.T, api client.Reader, key client.ObjectKey) string {
	t.Helper()
	app := controller.Resource("Application")
	if err := api.Get(t.Context(), key, app); err != nil {
		t.Fatal(err)
	}
	conditions, _, _ := unstructured.NestedSlice(app.Object, "status", "conditions")
	if len(conditions) != 1 {
		t.Fatal("missing status")
	}
	return conditions[0].(fields)["reason"].(string)
}

func TestPlatformTransition(t *testing.T) {
	for _, tc := range []struct{ name, reason string }{
		{"disabled", "BootstrapRequired"}, {"manual ready", "Reconciled"}, {"delegated ready", "Reconciled"},
		{"old schema", "Progressing"}, {"old failure", "Progressing"}, {"failed rollout", "ReconciliationFailed"}, {"foreign sync", "OwnershipConflict"},
		{"revoked during read", "WaitingForGit"}, {"lost response", "SourceWriteUnconfirmed"}, {"missing", "ClusterNotReady"}, {"ambiguous", "ClusterNotReady"},
		{"invalid", "InvalidCluster"}, {"app first", "WaitingForGit"}, {"new attempt", "WaitingForGit"},
		{"patch forbidden", "AwaitingDelegation"}, {"changed during read", "WaitingForGit"},
		{"changed path", "SourcePathChanged"}, {"missing source", "SourceMissing"}, {"foreign source", "OwnershipConflict"},
		{"release conflict", "ReleaseNameConflict"}, {"unconfirmed", "SourceWriteUnconfirmed"}, {"resync", "Progressing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			app := controller.Resource("Application")
			app.SetNamespace("apps")
			app.SetName(coreapi.PlatformName)
			app.SetUID(testApplicationUID)
			app.Object["spec"] = fields{"package": fields{"registry": "packages", "name": "releases/chomage"}, "digest": "sha256:" + strings.Repeat("d", 64), "version": "1.0.0"}
			source := controller.Resource("OCIRepository")
			source.SetNamespace(coreapi.PlatformNamespace)
			source.SetName(coreapi.PlatformSource)
			source.SetUID("source")
			source.Object["spec"] = fields{"ref": fields{"digest": "sha256:" + strings.Repeat("a", 64)}}
			cluster, sync := platformInputs(app, source)
			builder := fake.NewClientBuilder().WithStatusSubresource(app).WithObjects(app, packageRegistry(app), sync)
			switch tc.name {
			case "release conflict":
				release := controller.Resource("HelmRelease")
				release.SetName(app.GetName())
				release.SetNamespace(app.GetNamespace())
				builder.WithObjects(release)
			case "manual ready", "delegated ready", "old schema", "old failure", "failed rollout", "foreign sync":
				cluster.Object["spec"].(fields)["operator"] = fields{"selfUpdate": tc.name == "delegated ready"}
				pin := controller.SpecString(app, "digest")
				source.Object["spec"].(fields)["ref"] = fields{"digest": pin}
				source.SetGeneration(2)
				revision := "1.0.0@" + pin
				source.Object["status"] = fields{"artifact": fields{"revision": revision}, "observedGeneration": int64(2), "conditions": []any{fields{"type": "Ready", "status": "True", "observedGeneration": int64(2)}}}
				for _, name := range []string{coreapi.CRDSource, coreapi.PlatformSource} {
					child := sync.DeepCopy()
					child.SetName(name)
					child.Object["spec"] = fields{"sourceRef": fields{"kind": "OCIRepository", "name": coreapi.PlatformSource}, "wait": true}
					status := child.Object["status"].(fields)
					status["lastAppliedRevision"], status["lastAttemptedRevision"] = revision, revision
					if name == coreapi.CRDSource && tc.name == "old schema" {
						status["lastAppliedRevision"] = "older"
					}
					if name == coreapi.PlatformSource {
						switch tc.name {
						case "foreign sync":
							child.SetLabels(nil)
						case "old failure", "failed rollout":
							if tc.name == "old failure" {
								status["lastAttemptedRevision"] = "older"
							}
							status["conditions"].([]any)[0].(fields)["status"] = "False"
						}
					}
					builder.WithObjects(child)
				}
			case "disabled":
				cluster.Object["spec"].(fields)["operator"] = fields{"selfUpdate": false}
			case "invalid":
				cluster.Object["spec"].(fields)["operator"] = fields{"selfUpdate": "true"}
			case "ambiguous":
				other := cluster.DeepCopy()
				other.SetName("second")
				builder.WithObjects(other)
			case "app first":
				sync.Object["status"].(fields)["conditions"] = []any{fields{"type": "Reconciling", "status": "True"}, fields{"type": "Ready", "status": "True", "observedGeneration": int64(2)}}
			case "new attempt":
				sync.Object["status"].(fields)["lastAttemptedRevision"] = "other"
			case "foreign source":
				source.SetLabels(nil)
			}
			if tc.name != "missing" {
				builder.WithObjects(cluster)
			}
			if tc.name == "changed path" {
				source.Object["spec"].(fields)["url"] = "oci://registry.example.org/team/elsewhere"
			}
			if tc.name != "missing source" {
				builder.WithObjects(source)
			}
			patches, reads := 0, 0
			api := builder.WithInterceptorFuncs(interceptor.Funcs{
				List: func(ctx context.Context, cl client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
					err := cl.List(ctx, list, opts...)
					if err == nil && tc.name == "revoked during read" && reads > 0 {
						current := &list.(*unstructured.UnstructuredList).Items[0]
						current.SetResourceVersion("new")
						current.Object["spec"].(fields)["operator"] = fields{"selfUpdate": false}
					}
					return err
				},
				Get: func(ctx context.Context, cl client.WithWatch, key client.ObjectKey, o client.Object, opts ...client.GetOption) error {
					err := cl.Get(ctx, key, o, opts...)
					if key == client.ObjectKeyFromObject(sync) {
						reads++
						if tc.name == "changed during read" && reads == 2 {
							o.SetResourceVersion("new")
						}
					}
					return err
				},
				Patch: func(ctx context.Context, cl client.WithWatch, o client.Object, p client.Patch, opts ...client.PatchOption) error {
					patches++
					switch tc.name {
					case "patch forbidden":
						return apierrors.NewForbidden(schema.GroupResource{Resource: "ocirepositories"}, o.GetName(), nil)
					case "lost response":
						if err := cl.Patch(ctx, o, p, opts...); err != nil {
							t.Fatal(err)
						}
						return context.DeadlineExceeded
					case "unconfirmed":
						return nil
					}
					return cl.Patch(ctx, o, p, opts...)
				},
			}).Build()
			c := applicationController{api, api}
			req := platformRequest(ctx, cluster)[0]
			result, err := c.Reconcile(ctx, req)
			if req.NamespacedName != client.ObjectKeyFromObject(app) || (err != nil) != (tc.reason == "SourceWriteUnconfirmed") || err == nil && (result.RequeueAfter <= 0 || result.RequeueAfter > time.Minute) {
				t.Fatal(result, err)
			}
			if reason := appReason(t, api, req.NamespacedName); reason != tc.reason {
				t.Fatalf("expected %s, got %s", tc.reason, reason)
			}
			switch tc.name {
			case "resync":
				got := controller.Resource("OCIRepository")
				if err := api.Get(ctx, client.ObjectKeyFromObject(source), got); err != nil {
					t.Fatal(err)
				}
				got.Object["spec"].(fields)["ref"] = fields{"digest": "sha256:" + strings.Repeat("b", 64)}
				if err := api.Update(ctx, got); err != nil {
					t.Fatal(err)
				}
				for range 2 {
					if _, err := c.Reconcile(ctx, req); err != nil {
						t.Fatal(err)
					}
				}
				if patches != 2 {
					t.Fatal("drift or no-op failed", patches)
				}
			case "lost response":
				if _, err := c.Reconcile(ctx, req); err != nil || patches != 1 || appReason(t, api, req.NamespacedName) != "Progressing" {
					t.Fatal("lost response replayed or left unresolved", err)
				}
			case "patch forbidden", "unconfirmed":
				if patches != 1 {
					t.Fatal("missing attempted patch")
				}
			default:
				if patches != 0 {
					t.Fatal("unsafe update")
				}
			}
		})
	}
}

func TestMachineDependency(t *testing.T) {
	ctx := t.Context()
	app := controller.Resource("Application")
	app.SetName("welcome")
	app.SetNamespace("apps")
	app.SetUID(testApplicationUID)
	app.SetLabels(map[string]string{"kustomize.toolkit.fluxcd.io/name": coreapi.PlatformName, "kustomize.toolkit.fluxcd.io/namespace": coreapi.DefaultSync})
	app.Object["spec"] = fields{"package": fields{"registry": "packages", "name": "charts/http"}, "version": "1.0.0", "values": fields{"machine": "one"}}
	machine := controller.Resource("Machine")
	machine.SetName("one")
	machine.SetNamespace("apps")
	machine.Object["spec"] = fields{}
	unavailable := false
	api := fake.NewClientBuilder().WithIndex(controller.Resource("Application"), "machine", applicationMachines).
		WithStatusSubresource(app).WithObjects(app, applicationPackage(app), packageRegistry(app), applicationInstaller(app), applicationApproval(app)).WithInterceptorFuncs(interceptor.Funcs{
		Get: func(ctx context.Context, cl client.WithWatch, key client.ObjectKey, o client.Object, opts ...client.GetOption) error {
			if unavailable && key.Name == "one" {
				return context.DeadlineExceeded
			}
			return cl.Get(ctx, key, o, opts...)
		},
	}).Build()
	c := applicationController{api, api}
	key := client.ObjectKeyFromObject(app)
	check := func(want string) {
		t.Helper()
		result, err := c.Reconcile(ctx, ctrl.Request{NamespacedName: key})
		if (err != nil) != unavailable || err == nil && result.RequeueAfter <= 0 {
			t.Fatal(err, result)
		}
		if got := appReason(t, api, key); got != want {
			t.Fatalf("got %s, want %s", got, want)
		}
	}
	check("MachineNotFound")
	if err := api.Create(ctx, machine); err != nil {
		t.Fatal(err)
	}
	if requests := controller.RequestsFor(ctx, api, "Application", machine.GetNamespace(), client.MatchingFields{"machine": machine.GetName()}); len(requests) != 1 || requests[0].NamespacedName != key {
		t.Fatal("missed machine change")
	}
	check("WaitingForHelm")
	hr := controller.Resource("HelmRelease")
	if err := api.Get(ctx, key, hr); err != nil {
		t.Fatal(err)
	}
	version := hr.GetResourceVersion()
	if err := api.Get(ctx, key, app); err != nil {
		t.Fatal(err)
	}
	appVersion := app.GetResourceVersion()
	check("WaitingForHelm")
	if err := api.Get(ctx, key, app); err != nil || app.GetResourceVersion() != appVersion {
		t.Fatal("rewrote unchanged Application status", err)
	}
	unavailable = true
	check("MachineReadFailed")
	unavailable = false
	machine.Object["spec"] = fields{"provisioning": fields{"address": "192.0.2.1"}}
	if err := api.Update(ctx, machine); err != nil {
		t.Fatal(err)
	}
	check("WaitingForHelm")
	if err := api.Delete(ctx, machine); err != nil {
		t.Fatal(err)
	}
	check("MachineNotFound")
	for _, raw := range []any{nil, true, "", "Bad.Name", int64(3)} {
		if err := api.Get(ctx, key, app); err != nil {
			t.Fatal(err)
		}
		app.Object["spec"].(fields)["values"] = fields{"machine": raw}
		if err := api.Update(ctx, app); err != nil {
			t.Fatal(err)
		}
		check("InvalidMachineReference")
	}
	if err := api.Get(ctx, key, hr); err != nil || hr.GetResourceVersion() != version {
		t.Fatal("modified last valid release", err)
	}
}

func TestRegistryApprovalAndDelivery(t *testing.T) {
	ctx := t.Context()
	app := controller.Resource("Application")
	app.SetNamespace("apps")
	app.SetName("web")
	app.SetUID(testApplicationUID)
	app.SetGeneration(1)
	app.SetLabels(map[string]string{"kustomize.toolkit.fluxcd.io/name": coreapi.PlatformName, "kustomize.toolkit.fluxcd.io/namespace": coreapi.DefaultSync})
	app.Object["spec"] = fields{"package": fields{"registry": "packages", "name": "charts/http"}, "version": "1.0.0"}
	registry := packageRegistry(app)
	// The cached Registry condition says approved. No live approval exists.
	approval := applicationApproval(app)
	approval.Data = nil
	api := fake.NewClientBuilder().WithStatusSubresource(app, registry).WithObjects(app, registry, approval).Build()
	c := applicationController{Client: api, live: api}
	key := client.ObjectKeyFromObject(app)
	check := func(wantState, wantReason string) {
		t.Helper()
		if _, err := c.Reconcile(ctx, ctrl.Request{NamespacedName: key}); err != nil {
			t.Fatal(err)
		}
		if err := api.Get(ctx, key, app); err != nil {
			t.Fatal(err)
		}
		state, reason, message := source.ApplicationStatus(app.Object)
		if state != wantState || reason != wantReason || message == "" || wantReason == "RegistryUnapproved" && !strings.Contains(message, "Registry/packages") {
			t.Fatal(state, reason, message)
		}
	}
	check("Blocked", "RegistryUnapproved")
	if err := api.Create(ctx, applicationInstaller(app)); err != nil {
		t.Fatal(err)
	}
	check("Blocked", "RegistryUnapproved")
	if !apierrors.IsNotFound(api.Get(ctx, key, controller.Resource("HelmRelease"))) {
		t.Fatal("installer bypassed registry blocker")
	}
	delete(registry.Object, "status")
	if err := api.Status().Update(ctx, registry); err != nil {
		t.Fatal(err)
	}
	approval.Data = applicationApproval(app).Data
	if err := api.Update(ctx, approval); err != nil {
		t.Fatal(err)
	}
	check("Progressing", "WaitingForPackage")
	pkg := controller.Resource("OCIRepository")
	expected := applicationPackage(app)
	if err := api.Get(ctx, client.ObjectKeyFromObject(expected), pkg); err != nil {
		t.Fatal(err)
	}
	pkg.SetGeneration(1)
	pkg.Object["status"] = expected.Object["status"]
	if err := api.Update(ctx, pkg); err != nil {
		t.Fatal(err)
	}
	check("Progressing", "WaitingForHelm")
	hr := controller.Resource("HelmRelease")
	if err := api.Get(ctx, key, hr); err != nil {
		t.Fatal(err)
	}
	spec := hr.Object["spec"].(fields)
	if spec["targetNamespace"] != "chomage-work-default" || spec["postRenderers"] != nil {
		t.Fatal("unexpected override of the shared chart runtime")
	}
}

func TestSharedInstaller(t *testing.T) {
	ctx := t.Context()
	api := fake.NewClientBuilder().WithStatusSubresource(controller.Resource("Application")).
		WithIndex(controller.Resource("Application"), "installer", applicationInstallerIndex).Build()
	c := applicationController{Client: api, live: api}
	var installer *object
	for i, name := range []string{"metrics", "charts", "other"} {
		app := controller.Resource("Application")
		app.SetName(name)
		app.SetNamespace("apps")
		app.SetUID(testApplicationUID)
		app.SetLabels(map[string]string{"kustomize.toolkit.fluxcd.io/name": coreapi.PlatformName, "kustomize.toolkit.fluxcd.io/namespace": coreapi.DefaultSync})
		app.SetGeneration(1)
		app.Object["spec"] = fields{"package": fields{"registry": "packages", "name": "charts/http"}, "version": "1.0.0"}
		if i < 2 {
			app.Object["spec"].(fields)["namespace"] = "monitoring"
		}
		if err := api.Create(ctx, app); err != nil {
			t.Fatal(err)
		}
		if err := api.Create(ctx, applicationPackage(app)); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			installer = applicationInstaller(app)
			for _, obj := range []client.Object{packageRegistry(app), applicationApproval(app), installer} {
				if err := api.Create(ctx, obj); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	target := "chomage-work-monitoring"
	reqs := controller.RequestsFor(ctx, api, "Application", "apps", client.MatchingFields{"installer": target})
	if len(reqs) != 2 {
		t.Fatal("expected both Applications in monitoring", reqs)
	}
	for _, req := range reqs {
		if _, err := c.Reconcile(ctx, req); err != nil {
			t.Fatal(err)
		}
		h := controller.Resource("HelmRelease")
		if err := api.Get(ctx, req.NamespacedName, h); err != nil {
			t.Fatal(err)
		}
		spec := h.Object["spec"].(fields)
		if spec["serviceAccountName"] != target || spec["targetNamespace"] != target || spec["storageNamespace"] != target || spec["postRenderers"] != nil || spec["releaseName"] != req.Name {
			t.Fatal("incorrect shared release")
		}
		for _, action := range []string{"install", "upgrade"} {
			config := spec[action].(fields)
			if config["crds"] != "Skip" || config["strategy"].(fields)["name"] != "RetryOnFailure" {
				t.Fatal("expected scoped, retryable Helm action", action)
			}
		}
	}
}
