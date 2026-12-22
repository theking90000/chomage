package main

import (
	"os"
	"reflect"
	"strings"
	"testing"

	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/core/definitions"
	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/configuration/intent"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes/controller"
)

const grantInstance = "11223344-5566-7788-9900-aabbccddeeff"
const grantUID = "3503924c-5577-4133-9ca1-939a2263ebea"

func grantCatalog(t *testing.T, status bool) *catalog.Catalog {
	t.Helper()
	raw, err := os.ReadFile("../../http/chart/crds/httpmessages.yaml")
	if err != nil {
		t.Fatal(err)
	}
	crd := string(raw)
	if status {
		crd = strings.Replace(crd, "      schema:", "      subresources: {status: {}}\n      schema:", 1)
	}
	selected, err := intent.DistributionCatalog().Extend(map[string][]string{"web": {crd}})
	if err != nil {
		t.Fatal(err)
	}
	return selected
}

func TestRuntimeGrantScope(t *testing.T) {
	apps := map[string]coreapi.Application{"web": {Namespace: coreapi.IsolatedNamespace}}
	ids := map[string]string{"web": grantUID}
	selected := grantCatalog(t, true)
	grants, err := desiredGrants(grantInstance, apps, ids, selected)
	if err != nil {
		t.Fatal(err)
	}
	runtime := grants[apiPrefix+"web"]
	rules := []rbac.PolicyRule{
		{APIGroups: []string{"http.example.org"}, Resources: []string{"httpmessages"}, Verbs: []string{"get", "list", "watch"}},
		{APIGroups: []string{"http.example.org"}, Resources: []string{"httpmessages/status"}, Verbs: []string{"get", "patch", "update"}},
	}
	if !reflect.DeepEqual(runtime.role.Rules, rules) || runtime.binding.Subjects[0].Name != coreapi.ApplicationAccount(grantUID) || runtime.binding.Subjects[0].Namespace != coreapi.ApplicationNamespace("web") {
		t.Fatal("unexpected runtime grant")
	}
	apps["web"] = coreapi.Application{}
	grants, err = desiredGrants(grantInstance, apps, ids, selected)
	if err != nil || len(grants) != 1 || grants[flux.ExtensionReconciler].binding.Subjects[0].Name != flux.ExtensionReconciler {
		t.Fatal("unexpected shared grant", err)
	}
	if _, err := desiredGrants(grantInstance, apps, nil, selected); err == nil {
		t.Fatal("granted API access without a provider UID")
	}
}

func TestReconcileAPIGrants(t *testing.T) {
	const repo = "registry.example.org/team"
	type fields = map[string]any
	ctx := t.Context()
	labels := map[string]string{flux.OwnerLabel: flux.Owner, flux.InstanceLabel: grantInstance}
	owned := func(kind, name string) *unstructured.Unstructured {
		o := controller.Resource(kind)
		o.SetName(name)
		o.SetNamespace(coreapi.DefaultWorkloads)
		o.SetUID(grantUID)
		o.SetGeneration(1)
		o.SetLabels(map[string]string{"kustomize.toolkit.fluxcd.io/name": flux.Binding, "kustomize.toolkit.fluxcd.io/namespace": coreapi.DefaultSync})
		return o
	}
	app := owned("Application", "web")
	app.Object["spec"] = fields{"package": fields{"registry": "community", "name": "charts/http"}, "version": "1.0.0", "namespace": coreapi.IsolatedNamespace}
	registry := owned("Registry", "community")
	registry.Object["spec"] = fields{"repository": repo}
	approvals := &core.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: coreapi.RegistryApprovals, Namespace: coreapi.DefaultWorkloads, UID: grantInstance, Labels: labels}, Data: map[string]string{"community": repo, "community.credential": ""}}
	ready := func(kind, name, revision string) *unstructured.Unstructured {
		obj := owned(kind, name)
		if kind == "GitRepository" {
			obj.SetAPIVersion("source.toolkit.fluxcd.io/v1")
		}
		obj.SetNamespace(coreapi.DefaultSync)
		obj.SetLabels(labels)
		obj.Object["status"] = fields{"lastAppliedRevision": revision, "artifact": fields{"revision": revision}, "observedGeneration": int64(1), "conditions": []any{fields{"type": "Ready", "status": "True", "observedGeneration": int64(1)}}}
		return obj
	}
	revision := "main@sha1:" + strings.Repeat("a", 40)
	sync := ready("Kustomization", flux.ExtensionBinding, "stale")
	writes := 0
	api := fakeWorkloads(t, &writes, app, registry, approvals, ready("GitRepository", flux.Binding, revision), ready("Kustomization", flux.Binding, revision), sync)
	apps, ids, err := trustedApplications(ctx, api, grantInstance)
	if err != nil || ids["web"] != grantUID {
		t.Fatal("missing trusted provider", err)
	}
	if err := reconcileAccess(ctx, api, api); err != nil {
		t.Fatal(err)
	}
	if grants, err := observedGrants(ctx, api, grantInstance); err != nil || len(grants) != 0 {
		t.Fatal("granted access before Flux installed the definition", err)
	}
	// Observe the HTTP chart at the release digest. No chart approval or
	// additional declaration is needed to grant Flux and the runtime access.
	id := definitions.Name("web")
	digest := "sha256:" + strings.Repeat("a", 64)
	child := func(kind, name string, spec fields) *unstructured.Unstructured {
		obj := ready(kind, name, digest)
		obj.SetNamespace(coreapi.DefaultWorkloads)
		obj.SetOwnerReferences([]metav1.OwnerReference{{APIVersion: app.GetAPIVersion(), Kind: "Application", Name: "web", UID: grantUID, Controller: new(true)}})
		obj.Object["spec"] = spec
		return obj
	}
	path := repo + "/charts/http"
	target := coreapi.ApplicationNamespace("web")
	release := child("HelmRelease", "web", fields{"chart": definitions.ChartSource(apps["web"], coreapi.Registry{Repository: repo}, path), "serviceAccountName": target, "storageNamespace": target, "targetNamespace": target})
	release.Object["status"].(fields)["lastAttemptedRevisionDigest"] = digest
	src := child("OCIRepository", id, definitions.Source(path, digest, "community", ""))
	defs := child("Kustomization", id, definitions.Sync("web", grantUID, grantInstance))
	raw, err := os.ReadFile("../../http/chart/crds/httpmessages.yaml")
	if err != nil {
		t.Fatal(err)
	}
	crd := &unstructured.Unstructured{}
	if err := yaml.Unmarshal(raw, crd); err != nil {
		t.Fatal(err)
	}
	crd.SetLabels(map[string]string{flux.OwnerLabel: catalog.Owner, flux.InstanceLabel: grantInstance, coreapi.ApplicationLabel: "web", coreapi.ApplicationUIDLabel: grantUID, "kustomize.toolkit.fluxcd.io/name": id, "kustomize.toolkit.fluxcd.io/namespace": coreapi.DefaultWorkloads})
	crd.Object["status"] = fields{"conditions": []any{fields{"type": "NamesAccepted", "status": "True"}, fields{"type": "Established", "status": "True"}}}
	defs.Object["status"].(fields)["inventory"] = fields{"entries": []any{fields{"id": "_" + crd.GetName() + "_apiextensions.k8s.io_CustomResourceDefinition", "v": "v1"}}}
	for _, obj := range []client.Object{release, src, defs, crd} {
		if err := api.Create(ctx, obj); err != nil {
			t.Fatal(err)
		}
	}
	writes = 0
	for range 2 {
		if err := reconcileAccess(ctx, api, api); err != nil {
			t.Fatal(err)
		}
		if writes != 4 {
			t.Fatalf("expected two Roles and two bindings to converge, got %d writes", writes)
		}
	}
	selected := grantCatalog(t, false)
	complete := false
	run := func() map[string]apiGrant {
		t.Helper()
		if err := reconcileGrants(ctx, api, api, grantInstance, apps, ids, selected, complete); err != nil {
			t.Fatal(err)
		}
		result, err := observedGrants(ctx, api, grantInstance)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	original := run()
	if len(original) != 2 || !reflect.DeepEqual(original, run()) || writes != 4 {
		t.Fatal("grants did not converge")
	}
	selected = intent.DistributionCatalog()
	if !reflect.DeepEqual(original, run()) {
		t.Fatal("incomplete discovery withdrew grants")
	}
	complete = true
	selected = grantCatalog(t, true)
	if len(run()[apiPrefix+"web"].role.Rules) != 2 {
		t.Fatal("status subresource was not granted")
	}
	if err := api.Get(ctx, client.ObjectKeyFromObject(approvals), approvals); err != nil {
		t.Fatal(err)
	}
	approvals.Data = nil
	if err := api.Update(ctx, approvals); err != nil {
		t.Fatal(err)
	}
	selected = intent.DistributionCatalog()
	if err := reconcileGrants(ctx, api, api, grantInstance, apps, ids, selected, complete); err == nil {
		t.Fatal("accepted a stale identity")
	}
	apps, ids, err = trustedApplications(ctx, api, grantInstance)
	if err != nil {
		t.Fatal(err)
	}
	if got := run(); got[apiPrefix+"web"].binding != nil || got[flux.ExtensionReconciler].binding == nil {
		t.Fatal("runtime or pending Flux access did not reflect withdrawal")
	}
	if got := run(); len(got) != 1 || got[flux.ExtensionReconciler].binding == nil {
		t.Fatal("withdrew sync permission before pruning")
	}
	if err := api.Get(ctx, client.ObjectKeyFromObject(sync), sync); err != nil {
		t.Fatal(err)
	}
	sync.Object["status"].(fields)["lastAppliedRevision"] = revision
	if err := api.Update(ctx, sync); err != nil {
		t.Fatal(err)
	}
	if got := run(); got[flux.ExtensionReconciler].binding != nil {
		t.Fatal("obsolete sync grant retained")
	}
	if got := run(); len(got) != 0 {
		t.Fatal("retained obsolete roles")
	}
}

func TestRejectAdditionalBinding(t *testing.T) {
	b := grantFor(grantInstance, apiPrefix+"web", grantUID).binding
	b.Name = "foreign"
	b.UID = "synthetic-uid"
	live := fakeWorkloads(t, new(int), b)
	if _, err := observedGrants(t.Context(), live, grantInstance); err == nil {
		t.Fatal("accepted a dormant binding to a managed role")
	}
}
