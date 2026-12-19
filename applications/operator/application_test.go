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

func TestPlatformReconciliation(t *testing.T) {
	ctx := t.Context()
	key := client.ObjectKey{Namespace: "apps", Name: intent.PlatformName}
	digest := "sha256:" + strings.Repeat("a", 64)
	app := &object{Object: fields{"apiVersion": intent.LocalAPIVersion, "kind": "Application", "metadata": fields{"name": key.Name, "namespace": key.Namespace, "uid": "application"},
		"spec": fields{"package": "chomage", "version": "9.2.0", "digest": digest}}}
	source := resource("OCIRepository")
	source.SetName(intent.PlatformSource)
	source.SetNamespace(intent.OperatorNamespace)
	source.SetUID("source")
	source.Object["spec"] = fields{"ref": fields{"digest": "sha256:" + strings.Repeat("b", 64)}}
	for _, tc := range []string{"owned", "foreign", "disabled", "invalid", "unrelated account"} {
		t.Run(tc, func(t *testing.T) {
			a := app.DeepCopy()
			hr := resource("HelmRelease")
			hr.SetName(key.Name)
			hr.SetNamespace(key.Namespace)
			hr.SetUID("release")
			hr.SetOwnerReferences([]metav1.OwnerReference{{APIVersion: intent.LocalAPIVersion, Kind: "Application", Name: key.Name, UID: a.GetUID(), Controller: new(true)}})
			hr.Object["spec"] = fields{"serviceAccountName": "chomage-release"}
			switch tc {
			case "foreign":
				hr.SetOwnerReferences(nil)
			case "unrelated account":
				hr.Object["spec"] = fields{"serviceAccountName": "other"}
			case "invalid":
				a.Object["spec"].(fields)["digest"] = "latest"
			}
			deletes, writes := 0, 0
			api := fake.NewClientBuilder().WithStatusSubresource(app).WithObjects(a, source.DeepCopy(), hr).WithInterceptorFuncs(interceptor.Funcs{
				Get: func(ctx context.Context, cl client.WithWatch, k client.ObjectKey, o client.Object, opts ...client.GetOption) error {
					if k.Namespace == intent.OperatorNamespace && tc == "disabled" {
						return apierrors.NewForbidden(schema.GroupResource{Resource: "ocirepositories"}, k.Name, nil)
					}
					return cl.Get(ctx, k, o, opts...)
				},
				Delete: func(ctx context.Context, cl client.WithWatch, o client.Object, opts ...client.DeleteOption) error {
					pre := (&client.DeleteOptions{}).ApplyOptions(opts).Preconditions
					if pre == nil || *pre.UID != o.GetUID() || *pre.ResourceVersion != o.GetResourceVersion() || client.ObjectKeyFromObject(o) != key {
						t.Fatal("unguarded deletion")
					}
					deletes++
					return cl.Delete(ctx, o, opts...)
				},
				Patch: func(ctx context.Context, cl client.WithWatch, o client.Object, p client.Patch, opts ...client.PatchOption) error {
					if client.ObjectKeyFromObject(o) != client.ObjectKeyFromObject(source) {
						t.Fatal("patched wrong target")
					}
					writes++
					return cl.Patch(ctx, o, p, opts...)
				},
			}).Build()
			c := controller{Client: api, live: api}
			for range 3 {
				if err := c.reconcile(ctx, key); err != nil {
					t.Fatal(err)
				}
			}
			if tc == "owned" || tc == "disabled" {
				if deletes != 1 || !apierrors.IsNotFound(api.Get(ctx, key, resource("HelmRelease"))) {
					t.Fatal("obsolete release survived")
				}
			} else if deletes != 0 {
				t.Fatal("unsafe deletion")
			}
			if tc != "owned" {
				if writes != 0 {
					t.Fatal("unexpected write")
				}
				return
			}
			got := resource("OCIRepository")
			if err := api.Get(ctx, client.ObjectKeyFromObject(source), got); err != nil {
				t.Fatal(err)
			}
			if v, _, _ := unstructured.NestedString(got.Object, "spec", "ref", "digest"); v != digest || writes != 1 {
				t.Fatal("source did not converge once")
			}
		})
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
