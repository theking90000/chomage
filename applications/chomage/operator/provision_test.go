package main

import (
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
