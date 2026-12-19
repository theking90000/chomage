package main

import (
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic/fake"
)

func TestBootstrapOwnsOperator(t *testing.T) {
	api := fake.NewSimpleDynamicClient(runtime.NewScheme())
	c := controller{api.Resource(applications).Namespace("apps"), api.Resource(releases).Namespace("apps")}
	if err := c.reconcile(t.Context(), "chomage-operator"); err != nil || len(api.Actions()) != 0 {
		t.Fatal("controller tried to reconcile itself")
	}
	for name, pkg := range map[string]string{"chomage-operator": "http", "another": "operator"} {
		app := &object{Object: fields{"metadata": fields{"name": name, "uid": "example"}, "spec": fields{"package": pkg, "version": "1.0.0"}}}
		if releaseFor(app) != nil {
			t.Fatal("reserved release reached ordinary reconciliation")
		}
	}
}

func TestApplication(t *testing.T) {
	ctx := t.Context()
	api := fake.NewSimpleDynamicClient(runtime.NewScheme())
	c := controller{api.Resource(applications).Namespace("apps"), api.Resource(releases).Namespace("apps")}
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
