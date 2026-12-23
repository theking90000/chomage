package main

import (
	"cmp"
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
	"github.com/theking90000/chomage/distribution"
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
	selected, err := distribution.Catalog().Extend(map[string][]string{"web": {crd}})
	if err != nil {
		t.Fatal(err)
	}
	return selected
}

func TestRuntimeGrantScope(t *testing.T) {
	apps := map[string]coreapi.Application{"web": {Namespace: coreapi.IsolatedNamespace}}
	ids := map[string]string{"web": grantUID}
	selected := grantCatalog(t, true)
	grants, err := desiredGrants(grantInstance, apps, ids, nil, selected)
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
	grants, err = desiredGrants(grantInstance, apps, ids, nil, selected)
	if err != nil || len(grants) != 1 || grants[flux.ExtensionReconciler].binding.Subjects[0].Name != flux.ExtensionReconciler {
		t.Fatal("unexpected shared grant", err)
	}
	if _, err := desiredGrants(grantInstance, apps, nil, nil, selected); err == nil {
		t.Fatal("granted API access without a provider UID")
	}
}

func TestReconcileAPIGrants(t *testing.T) {
	testProviderGrants(t, false)
}

func TestDelegatedProviderGrants(t *testing.T) {
	testProviderGrants(t, true)
}

func testProviderGrants(t *testing.T, delegated bool) {
	const repo = "registry.example.org/team"
	const group = "http.chomage.dev"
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
	reg := coreapi.Registry{Repository: repo}
	if delegated {
		reg.APIGroups = map[string]string{group: "charts/http"}
		registry.Object["spec"].(fields)["apiGroups"] = fields{group: "charts/http"}
	}
	approvals := &core.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: coreapi.RegistryApprovals, Namespace: coreapi.DefaultWorkloads, UID: grantInstance, Labels: labels}, Data: reg.Approval("community")}
	publisher := approvals.Data[coreapi.GroupApprovalPrefix+group]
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
	apps, ids, err := trustedApplications(ctx, api, grantInstance, map[string]readRequest{})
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
	release := child("HelmRelease", "web", fields{"chart": definitions.ChartSource(apps["web"], reg, path), "serviceAccountName": target, "storageNamespace": target, "targetNamespace": target})
	release.Object["status"].(fields)["lastAttemptedRevisionDigest"] = digest
	src := child("OCIRepository", cmp.Or(publisher, id), definitions.Source(path, digest, "community", ""))
	defs := child("Kustomization", id, definitions.Sync("web", grantUID, grantInstance, publisher))
	raw, err := os.ReadFile("../../http/chart/crds/httpmessages.yaml")
	if err != nil {
		t.Fatal(err)
	}
	crd := &unstructured.Unstructured{}
	if err := yaml.Unmarshal(raw, crd); err != nil {
		t.Fatal(err)
	}
	crd.SetLabels(map[string]string{flux.OwnerLabel: definitions.Owner, flux.InstanceLabel: grantInstance, coreapi.ApplicationLabel: "web", coreapi.ApplicationUIDLabel: grantUID, "kustomize.toolkit.fluxcd.io/name": id, "kustomize.toolkit.fluxcd.io/namespace": coreapi.DefaultWorkloads})
	if delegated {
		crd.SetName("httpmessages." + group)
		crd.Object["spec"].(fields)["group"] = group
		markers := crd.GetLabels()
		markers[coreapi.PublisherLabel] = publisher
		crd.SetLabels(markers)
	}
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
	if delegated {
		g, err := observedGrants(ctx, api, grantInstance)
		if err != nil || len(g) != 2 || g[apiPrefix+"web"].role.Labels[coreapi.PublisherLabel] != publisher || g[flux.ExtensionReconciler].role.Rules[0].APIGroups[0] != group {
			t.Fatal("wrong delegated provider", err)
		}
		// Incomplete discovery of a substituted release cannot preserve a
		// delegated runtime grant, even when the Application UID is unchanged.
		if err := api.Get(ctx, client.ObjectKeyFromObject(app), app); err != nil {
			t.Fatal(err)
		}
		app.Object["spec"].(fields)["package"].(fields)["name"] = "charts/sibling"
		if err := api.Update(ctx, app); err != nil {
			t.Fatal(err)
		}
		if err := reconcileAccess(ctx, api, api); err != nil {
			t.Fatal(err)
		}
		if got, err := observedGrants(ctx, api, grantInstance); err != nil || got[apiPrefix+"web"].binding != nil {
			t.Fatal("substituted package retained its predecessor's grant", err)
		}
		if err := api.Get(ctx, client.ObjectKeyFromObject(approvals), approvals); err != nil {
			t.Fatal(err)
		}
		approvals.Data = (coreapi.Registry{Repository: repo}).Approval("community")
		if err := api.Update(ctx, approvals); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if err := reconcileAccess(ctx, api, api); err != nil {
				t.Fatal(err)
			}
		}
		if got, err := observedGrants(ctx, api, grantInstance); err != nil || len(got) != 0 {
			t.Fatal("delegated grants survived withdrawal", err)
		}
		if err := api.Get(ctx, client.ObjectKeyFromObject(crd), crd); err != nil {
			t.Fatal("lost retained definition", err)
		}
		return
	}
	selected := grantCatalog(t, false)
	complete := false
	run := func() map[string]apiGrant {
		t.Helper()
		if err := reconcileGrants(ctx, api, api, grantInstance, apps, ids, nil, selected, complete); err != nil {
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
	selected = distribution.Catalog()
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
	selected = distribution.Catalog()
	if err := reconcileGrants(ctx, api, api, grantInstance, apps, ids, nil, selected, complete); err == nil {
		t.Fatal("accepted a stale identity")
	}
	apps, ids, err = trustedApplications(ctx, api, grantInstance, map[string]readRequest{})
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
	b := grantFor(grantInstance, apiPrefix+"web", grantUID, "").binding
	b.Name = "foreign"
	b.UID = "synthetic-uid"
	live := fakeWorkloads(t, new(int), b)
	if _, err := observedGrants(t.Context(), live, grantInstance); err == nil {
		t.Fatal("accepted a dormant binding to a managed role")
	}
}

func TestRegistryRuntimeReads(t *testing.T) {
	ctx := t.Context()
	type fields = map[string]any
	const repo = "example.org/charts"
	const raw = `[{"apiGroups":["chomage.dev"],"resources":["machines"],"verbs":["get"],"resourceNames":["one"]}]`
	digest := "sha256:" + strings.Repeat("a", 64)
	obj := func(kind, name string) *unstructured.Unstructured {
		o := controller.Resource(kind)
		o.SetName(name)
		o.SetNamespace(coreapi.DefaultWorkloads)
		o.SetUID(grantUID)
		o.SetGeneration(1)
		o.SetLabels(map[string]string{"kustomize.toolkit.fluxcd.io/name": flux.Binding, "kustomize.toolkit.fluxcd.io/namespace": coreapi.DefaultSync})
		return o
	}
	reg := obj("Registry", "packages")
	reg.Object["spec"] = fields{"repository": repo, "runtimeRules": []any{fields{"apiGroups": []any{coreapi.Group}, "resources": []any{"machines"}, "verbs": []any{"get", "list"}}}}
	r, ok := coreapi.RegistryFromSpec(reg.Object["spec"].(fields))
	if !ok {
		t.Fatal("invalid Registry")
	}
	approval := &core.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: coreapi.RegistryApprovals, Namespace: coreapi.DefaultWorkloads, UID: grantInstance, Labels: map[string]string{flux.OwnerLabel: flux.Owner, flux.InstanceLabel: grantInstance}}, Data: r.Approval("packages")}
	app := obj("Application", "web")
	app.Object["spec"] = fields{"version": "1.0.0", "package": fields{"registry": "packages", "name": "http"}}
	a := coreapi.Application{Package: coreapi.Package{Registry: "packages", Name: "http"}, Version: "1.0.0"}
	pkg := obj("OCIRepository", definitions.PackageName("web"))
	pkg.SetLabels(map[string]string{coreapi.ApplicationLabel: "web", coreapi.ApplicationUIDLabel: grantUID, coreapi.RegistryLabel: "packages", flux.InstanceLabel: grantInstance})
	pkg.Object["spec"] = definitions.PackageSource(a, r, repo+"/http")
	hr := obj("HelmRelease", "web")
	for _, o := range []*unstructured.Unstructured{pkg, hr} {
		o.SetOwnerReferences([]metav1.OwnerReference{{APIVersion: app.GetAPIVersion(), Kind: "Application", Name: "web", UID: grantUID, Controller: new(true)}})
		o.Object["status"] = fields{"observedGeneration": int64(1), "conditions": []any{fields{"type": "Ready", "status": "True", "observedGeneration": int64(1)}}}
	}
	annotations := fields{coreapi.RuntimeAnnotation: raw}
	pkg.Object["status"].(fields)["artifact"] = fields{"revision": "1.0.0@" + digest, "metadata": annotations}
	resolve := func(ns, want string) coreapi.Application {
		a.Namespace = ns
		selected, _, reason := definitions.ResolvePackage(pkg.Object, "web", grantUID, grantInstance, a, r)
		if reason != want {
			t.Fatalf("got %s, expected %s", reason, want)
		}
		return selected
	}
	resolve("default", "IsolationRequired")
	annotations[coreapi.RuntimeAnnotation] = strings.Replace(raw, "get", "watch", 1)
	resolve("", "RuntimeAccessDenied")
	delete(annotations, coreapi.RuntimeAnnotation)
	if resolve("monitoring", "").Namespace != "monitoring" {
		t.Fatal("lost shared group")
	}
	annotations["chomage.dev/isolated"] = "true"
	if resolve("", "").Namespace != "isolated" {
		t.Fatal("ignored required isolation")
	}
	delete(annotations, "chomage.dev/isolated")
	annotations[coreapi.RuntimeAnnotation] = raw
	selected := resolve("", "")
	if selected.Namespace != "isolated" || selected.Digest != digest {
		t.Fatal("wrong placement or pin")
	}
	hr.Object["spec"] = definitions.ReleaseSpec("web", grantUID, selected, r, repo+"/http")
	hr.Object["status"].(fields)["lastAttemptedRevisionDigest"] = digest
	writes := 0
	api := fakeWorkloads(t, &writes, app, reg, approval, pkg)
	reconcile := func() apiGrant {
		t.Helper()
		if err := reconcileAccess(ctx, api, api); err != nil {
			t.Fatal(err)
		}
		grants, err := observedGrants(ctx, api, grantInstance)
		if err != nil {
			t.Fatal(err)
		}
		return grants[coreapi.ReadPrefix+"web"]
	}
	reconcile()
	if err := api.Create(ctx, hr); err != nil {
		t.Fatal(err)
	}
	if g := reconcile(); g.role == nil || g.binding != nil {
		t.Fatal("expected guard before binding")
	}
	g := reconcile()
	if g.binding == nil || g.binding.Subjects[0].Name != coreapi.ApplicationAccount(grantUID) || len(g.role.Rules) != 1 || !reflect.DeepEqual(g.role.Rules[0].ResourceNames, []string{"one"}) {
		t.Fatal("wrong grant")
	}
	before := writes
	reconcile()
	if writes != before {
		t.Fatal("converged grant changed")
	}
	app.Object["spec"].(fields)["values"] = fields{"replicas": int64(2)}
	if err := api.Update(ctx, app); err != nil {
		t.Fatal(err)
	}
	if g := reconcile(); g.binding != nil || g.role == nil {
		t.Fatal("upgrade must withdraw binding first")
	}
	if g := reconcile(); g.role != nil {
		t.Fatal("release still held after withdrawal")
	}
}
