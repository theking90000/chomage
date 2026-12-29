package main

import (
	"context"
	"slices"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic/fake"
	"sigs.k8s.io/external-dns/endpoint"
)

func TestControllerOwnership(t *testing.T) {
	domain := &u.Unstructured{Object: map[string]any{
		"apiVersion": "dns.chomage.dev/v1", "kind": "Domain",
		"metadata": map[string]any{"name": "example.com", "uid": "original", "generation": int64(1)},
		"spec":     map[string]any{"provider": "ovh", "credentials": "example-dns"},
	}}
	obj := &u.Unstructured{Object: map[string]any{
		"apiVersion": "dns.chomage.dev/v1", "kind": "DNSBinding",
		"metadata": map[string]any{"name": "web", "generation": int64(1)},
		"spec":     map[string]any{"name": "WWW.example.com.", "record": map[string]any{"type": "A", "value": "203.0.113.1"}},
	}}
	client := fake.NewSimpleDynamicClient(runtime.NewScheme(), domain, obj)
	p := &fakeDNS{records: []*endpoint.Endpoint{endpoint.NewEndpoint("www.example.com", "A", "192.0.2.1")}}
	failed := false
	c := reconciler{client, func(ctx context.Context, z zone) string {
		if z.Name != "example.com" || z.Credential != "example-dns" || z.Provider != "ovh" {
			t.Fatal(z)
		}
		if failed {
			return "CredentialUnavailable"
		}
		return reconcile(ctx, p, z)
	}}
	api := client.Resource(bindings)
	pass := func(reason string, addresses ...string) *u.Unstructured {
		t.Helper()
		if _, err := c.Reconcile(t.Context()); err != nil {
			t.Fatal(err)
		}
		got, err := api.Get(t.Context(), "web", metav1.GetOptions{})
		if err != nil || field(got, "status", "reason") != reason {
			t.Fatalf("binding %v, error %v", got, err)
		}
		if len(p.records) != 1 || !slices.Equal(p.records[0].Targets, addresses) {
			t.Fatalf("records %v", p.records)
		}
		return got
	}
	change := func(o *u.Unstructured, address string) {
		o.SetGeneration(o.GetGeneration() + 1)
		if err := u.SetNestedField(o.Object, address, "spec", "record", "value"); err != nil {
			t.Fatal(err)
		}
		if _, err := api.Update(t.Context(), o, metav1.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	pass("Published", "192.0.2.1", "203.0.113.1")
	client.ClearActions()
	got := pass("Published", "192.0.2.1", "203.0.113.1")
	for _, action := range client.Actions() {
		if action.GetVerb() == "update" {
			t.Fatal("rewrote unchanged status")
		}
	}
	change(got, "203.0.113.2")
	failed = true
	pass("CredentialUnavailable", "192.0.2.1", "203.0.113.1")
	failed = false
	got = pass("Published", "192.0.2.1", "203.0.113.2")
	delete(got.Object, "status")
	change(got, "203.0.113.3")
	pass("Published", "192.0.2.1", "203.0.113.2", "203.0.113.3")
	if err := client.Resource(domains).Delete(t.Context(), "example.com", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	pass("DomainUnavailable", "192.0.2.1", "203.0.113.2", "203.0.113.3")
}

func TestTemporaryTXTCleanup(t *testing.T) {
	ctx := t.Context()
	const host = "_acme-challenge.example.com"
	domain := &u.Unstructured{Object: map[string]any{
		"apiVersion": "dns.chomage.dev/v1", "kind": "Domain",
		"metadata": map[string]any{"name": "example.com", "uid": "domain", "generation": int64(1)},
	}}
	obj := &u.Unstructured{Object: map[string]any{
		"apiVersion": "dns.chomage.dev/v1", "kind": "DNSBinding",
		"metadata": map[string]any{"name": "temporary", "generation": int64(1)},
		"spec":     map[string]any{"name": host, "record": map[string]any{"type": "TXT", "value": "challenge"}},
	}}
	obj.SetAnnotations(map[string]string{cleanup: "true"})
	client := fake.NewSimpleDynamicClient(runtime.NewScheme(), domain, obj)
	api := client.Resource(bindings)
	p := &fakeDNS{records: []*endpoint.Endpoint{endpoint.NewEndpoint(host, "TXT", "outside")}}
	c := reconciler{client, func(ctx context.Context, z zone) string { return reconcile(ctx, p, z) }}
	pass := func() *u.Unstructured {
		t.Helper()
		if _, err := c.Reconcile(ctx); err != nil {
			t.Fatal(err)
		}
		b, err := api.Get(ctx, "temporary", metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	if b := pass(); !slices.Contains(b.GetFinalizers(), cleanup) || p.writes != 0 {
		t.Fatal("must finalize before publishing", b)
	}
	b := pass()
	if field(b, "status", "reason") != "Published" || len(p.records[0].Targets) != 2 {
		t.Fatal(b, p.records)
	}
	now := metav1.Now()
	b.SetDeletionTimestamp(&now)
	b.SetFinalizers(append(b.GetFinalizers(), "example.org/other"))
	if _, err := api.Update(ctx, b, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	p.ignore = true
	if b := pass(); !slices.Contains(b.GetFinalizers(), cleanup) || field(b, "status", "reason") != "VerifyFailed" {
		t.Fatal(b)
	}
	p.ignore = false
	b = pass()
	if !slices.Equal(b.GetFinalizers(), []string{"example.org/other"}) || len(p.records) != 1 || !slices.Equal(p.records[0].Targets, []string{"outside"}) {
		t.Fatal(b, p.records)
	}
}
