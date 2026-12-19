package main

import (
	"context"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/theking90000/chomage/configuration/intent"
)

func TestBootstrapOwnsOperator(t *testing.T) {
	for name, pkg := range map[string]string{"chomage-operator": "http", "another": "operator", "chomage": "http", "other": "chomage", "third": "chomage-crds"} {
		app := &object{Object: fields{"metadata": fields{"name": name, "uid": "example"}, "spec": fields{"package": pkg, "version": "1.0.0"}}}
		if releaseFor(app) != nil {
			t.Fatal("reserved release reached ordinary reconciliation")
		}
	}
}

func TestOperatorImage(t *testing.T) {
	ctx := t.Context()
	name := intent.PlatformName
	digest := "sha256:" + strings.Repeat("a", 64)
	app := &object{Object: fields{"apiVersion": "chomage.dev/v1", "kind": "Application", "metadata": fields{"name": name, "namespace": "apps"},
		"spec": fields{"package": "chomage", "version": "2.3.4", "values": fields{"image": fields{"digest": digest}}}}}
	hr := &object{Object: fields{"apiVersion": "helm.toolkit.fluxcd.io/v2", "kind": "HelmRelease", "metadata": fields{"name": intent.OperatorName, "annotations": fields{intent.PlatformVersionAnnotation: "2.3.4", intent.OperatorImageAnnotation: "sha256:" + strings.Repeat("b", 64)}, "namespace": intent.OperatorNamespace, "uid": "example", "resourceVersion": "12"},
		"status": fields{"history": []any{fields{"chartVersion": "1.1.0+0123456789ab"}}},
		"spec":   fields{"values": fields{"image": fields{"digest": "sha256:" + strings.Repeat("b", 64), "repository": "original"}}}}}
	enabled, writes := false, 0
	api := fake.NewClientBuilder().WithStatusSubresource(app).WithObjects(app, hr).WithInterceptorFuncs(interceptor.Funcs{
		Get: func(ctx context.Context, cl client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			if key.Namespace == intent.OperatorNamespace && !enabled {
				return apierrors.NewForbidden(schema.GroupResource{Resource: "helmreleases"}, name, nil)
			}
			return cl.Get(ctx, key, obj, opts...)
		},
		Patch: func(ctx context.Context, cl client.WithWatch, obj client.Object, p client.Patch, opts ...client.PatchOption) error {
			if obj.GetNamespace() != intent.OperatorNamespace || obj.GetName() != intent.OperatorName {
				t.Fatal("unexpected patch target")
			}
			writes++
			return cl.Patch(ctx, obj, p, opts...)
		},
	}).Build()
	// The informer still returns the previous digest, even after the API
	// has accepted the newer Application and HelmRelease.
	stale := app.DeepCopy()
	if err := unstructured.SetNestedField(stale.Object, "sha256:"+strings.Repeat("c", 64), "spec", "values", "image", "digest"); err != nil {
		t.Fatal(err)
	}
	cached := interceptor.NewClient(api, interceptor.Funcs{Get: func(ctx context.Context, cl client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
		if key.Namespace == "apps" {
			*obj.(*object) = *stale.DeepCopy()
			return nil
		}
		return cl.Get(ctx, key, obj, opts...)
	}})
	c := controller{Client: cached, live: api}
	for _, want := range []int{0, 1, 0} {
		writes = 0
		if err := c.reconcile(ctx, client.ObjectKeyFromObject(app)); err != nil {
			t.Fatal(err)
		}
		if writes != want {
			t.Fatalf("expected %d patches, got %d", want, writes)
		}
		enabled = true
	}
	got := resource("HelmRelease")
	if err := api.Get(ctx, client.ObjectKeyFromObject(hr), got); err != nil {
		t.Fatal(err)
	}
	if v, _, _ := unstructured.NestedString(got.Object, "spec", "values", "image", "digest"); v != digest {
		t.Fatal("image not changed")
	}
	latest := resource("Application")
	if err := api.Get(ctx, client.ObjectKeyFromObject(app), latest); err != nil {
		t.Fatal(err)
	}
	unstructured.RemoveNestedField(latest.Object, "spec", "values")
	if err := api.Update(ctx, latest); err != nil {
		t.Fatal(err)
	}
	if err := c.reconcile(ctx, client.ObjectKeyFromObject(app)); err != nil {
		t.Fatal(err)
	}
	if err := api.Get(ctx, client.ObjectKeyFromObject(hr), got); err != nil {
		t.Fatal(err)
	}
	if v, _, _ := unstructured.NestedString(got.Object, "spec", "values", "image", "digest"); writes != 1 || v != hr.GetAnnotations()[intent.OperatorImageAnnotation] {
		t.Fatal("removing the override must restore the protected default")
	}
	writes = 0
	if err := api.Get(ctx, client.ObjectKeyFromObject(app), latest); err != nil {
		t.Fatal(err)
	}
	latest.Object["spec"] = fields{"package": "chomage", "version": "2.4.0", "values": fields{"image": fields{"digest": "sha256:" + strings.Repeat("d", 64)}}}
	if err := api.Update(ctx, latest); err != nil {
		t.Fatal(err)
	}
	if err := c.reconcile(ctx, client.ObjectKeyFromObject(app)); err != nil {
		t.Fatal(err)
	}
	if err := api.Get(ctx, client.ObjectKeyFromObject(app), latest); err != nil {
		t.Fatal(err)
	}
	conditions, _, _ := unstructured.NestedSlice(latest.Object, "status", "conditions")
	if writes != 0 || len(conditions) != 1 || conditions[0].(fields)["reason"] != "BootstrapRequired" {
		t.Fatal("chart transition must be visible and leave the image untouched")
	}
}

func TestApplication(t *testing.T) {
	ctx := t.Context()
	app := &object{Object: fields{
		"apiVersion": "chomage.dev/v1", "kind": "Application",
		"metadata": fields{"name": "web", "namespace": "apps", "uid": "original", "generation": int64(1)},
		"spec":     fields{"package": "http", "version": "1.0.0", "values": fields{"replicas": int64(2)}, "serviceAccountName": "other", "kubeConfig": fields{}},
	}}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	api := fake.NewClientBuilder().WithStatusSubresource(resource("Application")).WithObjects(app).Build()
	c := controller{Client: api, live: api}
	key := client.ObjectKeyFromObject(app)
	reconcile := func() { t.Helper(); check(c.reconcile(ctx, key)) }
	get := func() *object { t.Helper(); h := resource("HelmRelease"); check(api.Get(ctx, key, h)); return h }
	readApp := func() *object { t.Helper(); a := resource("Application"); check(api.Get(ctx, key, a)); return a }
	reason := func() string {
		a := readApp()
		v, _, _ := unstructured.NestedSlice(a.Object, "status", "conditions")
		return v[0].(fields)["reason"].(string)
	}
	reconcile()
	h := get()
	spec := h.Object["spec"].(fields)
	chart := spec["chart"].(fields)["spec"].(fields)
	if !metav1.IsControlledBy(h, app) || spec["serviceAccountName"] != "chomage-release" || spec["kubeConfig"] != nil ||
		spec["values"].(fields)["replicas"] != int64(2) || chart["chart"] != "http" || chart["sourceRef"].(fields)["name"] != "chomage" || chart["version"] != "1.0.0" {
		t.Fatal("incorrect release")
	}
	if reason() != "WaitingForHelm" {
		t.Fatal("optimistic readiness")
	}
	h.SetGeneration(2)
	h.Object["status"] = fields{"conditions": []any{fields{"type": "Ready", "status": "True", "observedGeneration": int64(1)}}}
	check(api.Update(ctx, h))
	reconcile()
	if reason() != "WaitingForHelm" {
		t.Fatal("stale readiness")
	}
	h.Object["status"].(fields)["conditions"].([]any)[0].(fields)["observedGeneration"] = int64(2)
	check(api.Update(ctx, h))
	reconcile()
	if reason() != "ReleaseReady" {
		t.Fatal("missing readiness")
	}
	rev, hrRev := readApp().GetResourceVersion(), get().GetResourceVersion()
	reconcile()
	if rev != readApp().GetResourceVersion() || hrRev != get().GetResourceVersion() {
		t.Fatal("unnecessary write")
	}
	h = get()
	spec = h.Object["spec"].(fields)
	spec["serviceAccountName"] = "other"
	check(api.Update(ctx, h))
	reconcile()
	if get().Object["spec"].(fields)["serviceAccountName"] != "chomage-release" {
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
	reconcile()
}
