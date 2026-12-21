package main

import (
	"encoding/base64"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/theking90000/chomage/configuration/intent"
)

func TestProvisionedIdentity(t *testing.T) {
	ctx := t.Context()
	key := client.ObjectKey{Namespace: "apps", Name: "web"}
	app := resource("Application")
	app.SetName(key.Name)
	app.SetNamespace(key.Namespace)
	app.SetUID("11223344-5566-7788-9900-aabbccddeeff")
	registry := resource("Registry")
	registry.SetUID("22334455-6677-8899-aabb-ccddeeff0011")
	registry.SetGeneration(2)
	b := boundary(key, string(app.GetUID()), "")
	if b.runtime.GetName() != intent.ApplicationAccount(string(app.GetUID())) || installerReady(b.installer, app, registry) {
		t.Fatal("unconfirmed installer")
	}
	objects := []client.Object{b.namespace, b.installer, b.runtime, b.binding}
	for _, o := range objects {
		o.SetUID("child")
	}
	api := fake.NewClientBuilder().WithObjects(append(objects, app)...).Build()
	p := provisioner{Client: api, live: api}
	read := func(want *object) *object {
		t.Helper()
		o, err := p.observe(ctx, want)
		if err != nil || o == nil {
			t.Fatal(want.GetKind(), err)
		}
		return o
	}
	install := func() {
		t.Helper()
		if err := p.install(ctx, boundary(key, string(app.GetUID()), ""), read(b.installer), app, registryRevision(registry)); err != nil {
			t.Fatal(err)
		}
	}
	install()
	first := read(b.installer)
	if !installerReady(first, app, registry) {
		t.Fatal("ready marker missing")
	}
	install()
	if read(b.installer).GetResourceVersion() != first.GetResourceVersion() {
		t.Fatal("unexpected second write")
	}
	// A conflicting binding invalidates the installer until it is repaired.
	drift := read(b.binding)
	subjects := drift.Object["subjects"]
	drift.Object["subjects"] = []any{}
	if err := api.Update(ctx, drift); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		before := read(b.installer)
		version := before.GetResourceVersion()
		if err := p.install(ctx, b, before, app, registryRevision(registry)); err != errBindingConflict {
			t.Fatal("accepted a conflicting binding", err)
		}
		blocked := read(b.installer)
		if installerReady(blocked, app, registry) || blocked.GetLabels()[problemLabel] != "InstallerBindingConflict" ||
			i == 1 && version != blocked.GetResourceVersion() {
			t.Fatal("stale or repeatedly written installer condition")
		}
	}
	drift.Object["subjects"] = subjects
	if err := api.Update(ctx, drift); err != nil {
		t.Fatal(err)
	}
	install()
	if !installerReady(read(b.installer), app, registry) {
		t.Fatal("installer did not recover")
	}
	registry.SetGeneration(3)
	if installerReady(first, app, registry) {
		t.Fatal("accepted changed Registry")
	}
	registry.SetGeneration(2)
	replacement := app.DeepCopy()
	replacement.SetUID("33445566-7788-9900-aabb-ccddeeff0011")
	if installerReady(first, replacement, registry) {
		t.Fatal("reused old authority")
	}
	if err := api.Delete(ctx, app); err != nil {
		t.Fatal(err)
	}
	hr := resource("HelmRelease")
	hr.SetName(key.Name)
	hr.SetNamespace(key.Namespace)
	if err := api.Create(ctx, hr); err != nil {
		t.Fatal(err)
	}
	if _, err := p.reconcile(ctx, key); err != nil {
		t.Fatal(err)
	}
	read(b.binding)
	if err := api.Delete(ctx, hr); err != nil {
		t.Fatal(err)
	}
	if _, err := p.reconcile(ctx, key); err != nil {
		t.Fatal(err)
	}
	read(b.namespace)
	for _, o := range []*object{b.installer, b.runtime, b.binding} {
		if !apierrors.IsNotFound(api.Get(ctx, client.ObjectKeyFromObject(o), o.DeepCopy())) {
			t.Fatal("retained", o.GetKind())
		}
	}
}

func TestProvisionerRegistry(t *testing.T) {
	const uid = "11223344-5566-7788-9900-aabbccddeeff"
	app := resource("Application")
	app.SetNamespace("apps")
	app.SetName("web")
	app.SetLabels(map[string]string{"kustomize.toolkit.fluxcd.io/name": intent.PlatformName, "kustomize.toolkit.fluxcd.io/namespace": intent.DefaultSync})
	registry := resource("Registry")
	registry.SetName("packages")
	registry.SetNamespace("apps")
	registry.SetLabels(app.GetLabels())
	registry.SetUID(uid)
	registry.SetGeneration(1)
	registry.Object["spec"] = fields{"repository": "example.org/team", "credential": "pull"}
	ns := &object{Object: fields{"apiVersion": "v1", "kind": "Namespace"}}
	ns.SetName("apps")
	ns.SetUID(uid)
	ns.SetLabels(map[string]string{ownerLabel: "bootstrap", instanceLabel: uid})
	repo := resource("ConfigMap")
	repo.SetNamespace("apps")
	repo.SetName(intent.RegistryApprovals)
	repo.SetUID(uid)
	repo.SetLabels(map[string]string{ownerLabel: "bootstrap", instanceLabel: uid, intent.RegistryCredentialLabel: "pull"})
	secret := &object{Object: fields{"apiVersion": "v1", "kind": "Secret", "type": dockerType}}
	secret.SetNamespace("apps")
	secret.SetName(intent.ChartSecret("packages"))
	secret.SetUID(uid)
	secret.SetLabels(repo.GetLabels())
	login, err := intent.EncodeRegistryLogin(intent.Registry{Repository: "example.org/team", Credential: "pull"}, "fixture", []byte("synthetic"))
	if err != nil {
		t.Fatal(err)
	}
	secret.Object["data"] = fields{dockerKey: base64.StdEncoding.EncodeToString(login)}
	repo.Object["data"] = fields{"packages": "example.org/team", "packages.credential": "pull"}
	lookup := func() (string, string, error) {
		api := fake.NewClientBuilder().WithObjects(registry, ns, repo, secret).Build()
		return (provisioner{live: api}).registry(t.Context(), app, intent.Package{Registry: "packages", Name: "web"})
	}
	if revision, pull, err := lookup(); err != nil || revision != uid+"-1" || pull == "" {
		t.Fatal("trusted registry unavailable", err)
	}
	registry.Object["spec"].(fields)["credential"] = "other"
	if _, _, err := lookup(); err == nil {
		t.Fatal("used an unapproved credential")
	}
}
