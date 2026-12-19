package main

import (
	"strings"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	ktesting "k8s.io/client-go/testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic/fake"
)

func TestBootstrapOwnsOperator(t *testing.T) {
	api := fake.NewSimpleDynamicClient(runtime.NewScheme())
	c := controller{apps: api.Resource(applications).Namespace("apps"), helm: api.Resource(releases).Namespace("apps"), system: api.Resource(releases).Namespace("chomage-system")}
	if err := c.reconcile(t.Context(), "chomage-operator"); err != nil || len(api.Actions()) != 1 || api.Actions()[0].GetResource() != applications {
		t.Fatal("controller tried to reconcile itself")
	}
	for name, pkg := range map[string]string{"chomage-operator": "http", "another": "operator"} {
		app := &object{Object: fields{"metadata": fields{"name": name, "uid": "example"}, "spec": fields{"package": pkg, "version": "1.0.0"}}}
		if releaseFor(app) != nil {
			t.Fatal("reserved release reached ordinary reconciliation")
		}
	}
}

func TestOperatorImage(t *testing.T) {
	ctx := t.Context()
	api := fake.NewSimpleDynamicClient(runtime.NewScheme())
	c := controller{apps: api.Resource(applications).Namespace("apps"), system: api.Resource(releases).Namespace(intent.OperatorNamespace)}
	name := intent.OperatorName
	digest := "sha256:" + strings.Repeat("a", 64)
	app := &object{Object: fields{"apiVersion": "chomage.dev/v1", "kind": "Application", "metadata": fields{"name": name, "namespace": "apps"},
		"spec": fields{"package": "operator", "version": "1.0.0", "values": fields{"image": fields{"digest": digest}}}}}
	if _, err := c.apps.Create(ctx, app, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	hr := &object{Object: fields{"apiVersion": "helm.toolkit.fluxcd.io/v2", "kind": "HelmRelease", "metadata": fields{"name": name, "namespace": intent.OperatorNamespace, "uid": "example", "resourceVersion": "12"},
		"spec": fields{"values": fields{"image": fields{"digest": "sha256:" + strings.Repeat("b", 64), "repository": "original"}}}}}
	if _, err := c.system.Create(ctx, hr, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	enabled := false
	api.PrependReactor("get", "helmreleases", func(a ktesting.Action) (bool, runtime.Object, error) {
		if enabled {
			return false, nil, nil
		}
		return true, nil, apierrors.NewForbidden(releases.GroupResource(), name, nil)
	})
	for _, want := range []int{0, 1, 0} {
		api.ClearActions()
		if err := c.reconcile(ctx, name); err != nil {
			t.Fatal(err)
		}
		writes := 0
		for _, a := range api.Actions() {
			if a.GetVerb() == "get" {
				continue
			}
			if a.GetVerb() != "patch" || a.GetNamespace() != intent.OperatorNamespace {
				t.Fatal("unexpected write", a)
			}
			writes++
		}
		if writes != want {
			t.Fatalf("expected %d patches, got %d", want, writes)
		}
		enabled = true
	}
	got, err := c.system.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if v, _, _ := unstructured.NestedString(got.Object, "spec", "values", "image", "digest"); v != digest {
		t.Fatal("image not changed")
	}
}

func TestApplication(t *testing.T) {
	ctx := t.Context()
	api := fake.NewSimpleDynamicClient(runtime.NewScheme())
	c := controller{apps: api.Resource(applications).Namespace("apps"), helm: api.Resource(releases).Namespace("apps"), system: api.Resource(releases).Namespace("chomage-system")}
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
	_, err := c.apps.Create(ctx, app, metav1.CreateOptions{})
	check(err)
	reconcile := func() { t.Helper(); check(c.reconcile(ctx, "web")) }
	get := func() *object {
		t.Helper()
		h, err := c.helm.Get(ctx, "web", metav1.GetOptions{})
		check(err)
		return h
	}
	reason := func() string {
		a, err := c.apps.Get(ctx, "web", metav1.GetOptions{})
		check(err)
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
	_, err = c.helm.Update(ctx, h, metav1.UpdateOptions{})
	check(err)
	reconcile()
	if reason() != "WaitingForHelm" {
		t.Fatal("stale readiness")
	}
	h.Object["status"].(fields)["conditions"].([]any)[0].(fields)["observedGeneration"] = int64(2)
	_, err = c.helm.Update(ctx, h, metav1.UpdateOptions{})
	check(err)
	reconcile()
	if reason() != "ReleaseReady" {
		t.Fatal("missing readiness")
	}
	api.ClearActions()
	reconcile()
	for _, a := range api.Actions() {
		if a.GetVerb() != "get" {
			t.Fatal("unnecessary write", a.GetVerb())
		}
	}
	spec["serviceAccountName"] = "other"
	_, err = c.helm.Update(ctx, h, metav1.UpdateOptions{})
	check(err)
	reconcile()
	if get().Object["spec"].(fields)["serviceAccountName"] != "chomage-release" {
		t.Fatal("drift survived")
	}
	h.SetOwnerReferences(nil)
	_, err = c.helm.Update(ctx, h, metav1.UpdateOptions{})
	check(err)
	reconcile()
	if reason() != "ReleaseNameConflict" || get().Object["spec"].(fields)["serviceAccountName"] != "other" {
		t.Fatal("adopted foreign release")
	}
	check(c.apps.Delete(ctx, "web", metav1.DeleteOptions{}))
	api.ClearActions()
	reconcile()
	if len(api.Actions()) != 1 {
		t.Fatal("reconciled a missing Application")
	}
}
