package main

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	core "k8s.io/api/core/v1"
	v1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/flux/source"
	"github.com/theking90000/chomage/integrations/kubernetes/controller"
)

const (
	instance = "11223344-5566-7788-9900-aabbccddeeff"
	uid      = "3503924c-5577-4133-9ca1-939a2263ebea"
	repo     = "registry.example.org/team"
	ns       = "chomage-apps"
	crd      = "httpmessages.http.example.org"
)

type fields = map[string]any

func application(name string, pinned bool) (*unstructured.Unstructured, *unstructured.Unstructured) {
	app := controller.Resource("Application")
	app.SetName(name)
	app.SetNamespace(ns)
	app.SetGeneration(2)
	app.SetUID(uid)
	app.SetLabels(map[string]string{"kustomize.toolkit.fluxcd.io/name": intent.PlatformName, "kustomize.toolkit.fluxcd.io/namespace": intent.DefaultSync})
	spec := fields{"package": fields{"registry": "community", "name": "charts/http"}, "version": "1.0.0"}
	if pinned {
		spec["digest"] = "sha256:" + strings.Repeat("a", 64)
	}
	app.Object["spec"] = spec
	d := source.Application(app.Object)
	target := d.WorkloadNamespace(name)
	hr := controller.Resource("HelmRelease")
	hr.SetName(name)
	hr.SetGeneration(2)
	hr.SetNamespace(ns)
	hr.SetOwnerReferences([]metav1.OwnerReference{{APIVersion: app.GetAPIVersion(), Kind: "Application", Name: name, UID: uid, Controller: new(true)}})
	hr.Object["spec"] = fields{
		"releaseName": name, "serviceAccountName": target, "storageNamespace": target, "targetNamespace": target,
		"chart": source.ChartSource(d, intent.Registry{Repository: repo}, repo+"/charts/http"),
	}
	return app, hr
}

func fixture(t *testing.T, other ...client.Object) (*reconciler, client.Client) {
	t.Helper()
	scheme := runtime.NewScheme()
	if core.AddToScheme(scheme) != nil || v1.AddToScheme(scheme) != nil {
		t.Fatal("cannot register types")
	}
	cm := func(name string, data map[string]string) *core.ConfigMap {
		return &core.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, UID: instance, Labels: map[string]string{ownerLabel: "bootstrap", instanceLabel: instance}}, Data: data}
	}
	app, hr := application("web", true)
	registry := controller.Resource("Registry")
	registry.SetName("community")
	registry.SetNamespace(ns)
	registry.SetLabels(app.GetLabels())
	registry.Object["spec"] = fields{"repository": repo}
	api := fake.NewClientBuilder().WithScheme(scheme).WithObjects(app, hr, registry,
		cm(intent.RegistryApprovals, map[string]string{"community": repo, "community.credential": ""}),
		cm(catalog.Approvals, map[string]string{"web": repo + "/charts/http", "other": repo + "/charts/http"}),
		cm(catalog.Observations, nil),
	).WithObjects(other...).WithInterceptorFuncs(interceptor.Funcs{
		Create: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			obj.SetUID("crd-uid")
			return cl.Create(ctx, obj, opts...)
		},
	}).Build()
	raw, err := os.ReadFile("../../http/chart/crds/httpmessages.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return &reconciler{live: api, api: api, namespace: ns, fetch: func(context.Context, intent.Registry, intent.Application, string, []byte) ([]string, error) {
		return []string{string(raw)}, nil
	}}, api
}

func observe(t *testing.T, c *reconciler, reason string) *core.ConfigMap {
	t.Helper()
	if err := c.reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	var out core.ConfigMap
	if err := c.get(t.Context(), catalog.Observations, &out); err != nil {
		t.Fatal(err)
	}
	if reason == "" && len(out.Data) == 0 {
		return &out
	}
	var o catalog.Observation
	if json.Unmarshal([]byte(out.Data["web"]), &o) != nil || o.Reason != reason || o.UID != uid || o.Generation != 2 {
		t.Fatalf("expected %s, got %v", reason, out.Data)
	}
	return &out
}

func TestProviderLifecycle(t *testing.T) {
	c, api := fixture(t)
	ctx := t.Context()
	observe(t, c, "WaitingForEstablishment")
	c.fetch = func(context.Context, intent.Registry, intent.Application, string, []byte) ([]string, error) {
		t.Fatal("fetched an unchanged digest")
		return nil, nil
	}
	read := func() *v1.CustomResourceDefinition {
		t.Helper()
		var d v1.CustomResourceDefinition
		if err := api.Get(ctx, client.ObjectKey{Name: crd}, &d); err != nil {
			t.Fatal(err)
		}
		return &d
	}
	d := read()
	d.Status.Conditions = []v1.CustomResourceDefinitionCondition{{Type: v1.Established, Status: v1.ConditionTrue}}
	if err := api.Status().Update(ctx, d); err != nil {
		t.Fatal(err)
	}
	before := observe(t, c, "Ready")
	var o catalog.Observation
	if json.Unmarshal([]byte(before.Data["web"]), &o) != nil || o.Path != repo+"/charts/http" || !slices.Equal(o.Definitions, []string{crd}) {
		t.Fatal("missing active definition", before.Data)
	}
	if after := observe(t, c, "Ready"); after.ResourceVersion != before.ResourceVersion || read().ResourceVersion != d.ResourceVersion {
		t.Fatal("converged pass wrote to Kubernetes")
	}
	d.Spec.Versions[0].Schema.OpenAPIV3Schema.Description = "drift"
	if err := api.Update(ctx, d); err != nil {
		t.Fatal(err)
	}
	observe(t, c, "WaitingForEstablishment")
	observe(t, c, "Ready")
	d = read()
	if d.Spec.Versions[0].Schema.OpenAPIV3Schema.Description != "" {
		t.Fatal("did not repair schema drift")
	}
	d.Spec.Versions[0].Name = "v2"
	if err := api.Update(ctx, d); err != nil {
		t.Fatal(err)
	}
	observe(t, c, "DefinitionConflict")
	app, _ := application("web", true)
	if err := api.Delete(ctx, app); err != nil {
		t.Fatal(err)
	}
	observe(t, c, "")
	if read().ResourceVersion != d.ResourceVersion {
		t.Fatal("modified or deleted retained definition")
	}
}

func TestGroupConflicts(t *testing.T) {
	other, hr := application("other", true)
	svc := &unstructured.Unstructured{Object: fields{"apiVersion": "apiregistration.k8s.io/v1", "kind": "APIService", "metadata": fields{"name": "v1.http.example.org"}, "spec": fields{"group": "http.example.org", "service": fields{"name": "foreign"}}}}
	foreign := &v1.CustomResourceDefinition{ObjectMeta: metav1.ObjectMeta{Name: "others.http.example.org", UID: "foreign"}, Spec: v1.CustomResourceDefinitionSpec{Group: "http.example.org"}}
	retained := foreign.DeepCopy()
	retained.Labels = map[string]string{
		ownerLabel: catalog.Owner, instanceLabel: instance, intent.ApplicationLabel: "web",
		intent.ApplicationUIDLabel: "30384f4d-bd1f-46a9-9b06-128ec2fae63d",
	}
	for name, objects := range map[string][]client.Object{
		"two charts": {other, hr}, "aggregated": {svc}, "foreign": {foreign}, "recreated": {retained},
	} {
		t.Run(name, func(t *testing.T) {
			c, api := fixture(t, objects...)
			out := observe(t, c, "DefinitionConflict")
			if name == "two charts" && !strings.Contains(out.Data["other"], "DefinitionConflict") {
				t.Fatal("chose a winner by list order")
			}
			var live v1.CustomResourceDefinitionList
			if err := api.List(t.Context(), &live); err != nil {
				t.Fatal(err)
			}
			for _, d := range live.Items {
				if d.Name == crd {
					t.Fatal("installed conflicting CRD")
				}
			}
		})
	}
}

func TestObservedDigestAndApproval(t *testing.T) {
	c, api := fixture(t)
	ctx := t.Context()
	app, hr := application("web", false)
	update := func(obj client.Object) {
		t.Helper()
		old := obj.DeepCopyObject().(client.Object)
		if err := api.Get(ctx, client.ObjectKeyFromObject(obj), old); err != nil {
			t.Fatal(err)
		}
		obj.SetResourceVersion(old.GetResourceVersion())
		if err := api.Update(ctx, obj); err != nil {
			t.Fatal(err)
		}
	}
	update(app)
	hr.Object["status"] = fields{"lastAttemptedGeneration": int64(1), "lastAttemptedRevisionDigest": "sha256:" + strings.Repeat("b", 64)}
	update(hr)
	c.fetch = func(_ context.Context, _ intent.Registry, d intent.Application, _ string, _ []byte) ([]string, error) {
		if d.Digest != "sha256:"+strings.Repeat("b", 64) {
			t.Fatal("did not use Flux digest")
		}
		return nil, nil
	}
	observe(t, c, "WaitingForDigest")
	hr.Object["status"].(fields)["lastAttemptedGeneration"] = int64(2)
	update(hr)
	out := observe(t, c, "Ready")
	if !strings.Contains(out.Data["web"], "sha256:"+strings.Repeat("b", 64)) {
		t.Fatal("omitted digest of an ordinary chart")
	}
	var a core.ConfigMap
	if err := c.get(ctx, catalog.Approvals, &a); err != nil {
		t.Fatal(err)
	}
	a.Data["web"] = repo + "/other"
	update(&a)
	observe(t, c, "ProviderNotApproved")
}

func TestApprovalWithdrawnDuringPull(t *testing.T) {
	c, api := fixture(t)
	fetch := c.fetch
	c.fetch = func(ctx context.Context, r intent.Registry, d intent.Application, user string, token []byte) ([]string, error) {
		var a core.ConfigMap
		if err := c.get(ctx, catalog.Approvals, &a); err != nil {
			t.Fatal(err)
		}
		delete(a.Data, "web")
		if err := api.Update(ctx, &a); err != nil {
			t.Fatal(err)
		}
		return fetch(ctx, r, d, user, token)
	}
	observe(t, c, "ProviderChanged")
	var live v1.CustomResourceDefinitionList
	if err := api.List(t.Context(), &live); err != nil || len(live.Items) > 0 {
		t.Fatal("installed a definition after approval was withdrawn", err)
	}
}
