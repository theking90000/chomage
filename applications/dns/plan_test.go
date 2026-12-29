package main

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/theking90000/chomage/applications/dns/names"

	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/external-dns/endpoint"
	"sigs.k8s.io/external-dns/plan"
	"sigs.k8s.io/external-dns/provider"
)

type fakeDNS struct {
	provider.BaseProvider
	records []*endpoint.Endpoint
	writes  int
	ignore  bool
}

func (f *fakeDNS) Records(context.Context) ([]*endpoint.Endpoint, error) { return f.records, nil }
func (f *fakeDNS) ApplyChanges(_ context.Context, c *plan.Changes) error {
	f.writes++
	if f.ignore {
		return nil
	}
	for _, old := range append(c.Delete, c.UpdateOld...) {
		f.records = slices.DeleteFunc(f.records, func(ep *endpoint.Endpoint) bool { return old == ep })
	}
	f.records = append(f.records, c.Create...)
	f.records = append(f.records, c.UpdateNew...)
	return nil
}

func TestContributions(t *testing.T) {
	p := &fakeDNS{records: []*endpoint.Endpoint{endpoint.NewEndpoint("example.com", "TXT", "outside")}}
	a, b, c := &binding{Name: "example.com"}, &binding{Name: "example.com"}, &binding{Name: "example.com"}
	z := zone{Bindings: []*binding{a, b, c}}
	check := func(want ...string) {
		t.Helper()
		if got := reconcile(t.Context(), p, z); got != "Ready" {
			t.Fatal(got)
		}
		if len(p.records) != 1 || !slices.Equal(p.records[0].Targets, want) {
			t.Fatalf("got %v, want %v", p.records, want)
		}
		for _, b := range z.Bindings {
			b.Previous = slices.Clone(b.Desired)
		}
	}
	a.resolveRecord("cloudflare", "TXT", "outside")
	b.resolveRecord("cloudflare", "TXT", "shared")
	c.resolveRecord("cloudflare", "TXT", "shared")
	check("outside", "shared")
	if a.Desired[0].Owned || !b.Desired[0].Owned || !c.Desired[0].Owned {
		t.Fatal("incorrect ownership")
	}
	a.resolveRecord("cloudflare", "TXT", "another")
	b.resolveRecord("cloudflare", "TXT", "changed")
	check("outside", "shared", "another", "changed")
	z.Bindings = []*binding{c}
	c.resolveRecord("cloudflare", "TXT", "final")
	check("outside", "another", "changed", "final")
	z.Bindings = nil
	check("outside", "another", "changed", "final")
	if p.writes != 3 {
		t.Fatal(p.writes)
	}
}

func TestConflictsAndVerification(t *testing.T) {
	p := &fakeDNS{records: []*endpoint.Endpoint{endpoint.NewEndpointWithTTL("example.com", "TXT", 300, "keep")}}
	b := &binding{Name: "example.com", TTL: 60}
	z := zone{Bindings: []*binding{b}}
	b.resolveRecord("cloudflare", "TXT", "mine")
	if reconcile(t.Context(), p, z) != "Ready" || b.Reason != "TTLConflict" {
		t.Fatal(b)
	}
	b.resolveRecord("cloudflare", "CNAME", "www.example.com")
	reconcile(t.Context(), p, z)
	if b.Reason != "CNAMEConflict" || p.writes != 0 {
		t.Fatal(b)
	}
	b.resolveRecord("ovh", "MX", "10 mail.example.com.")
	if b.Reason != "UnsupportedRecord" {
		t.Fatal(b)
	}
	b.TTL = 0
	b.resolveRecord("cloudflare", "TXT", "mine")
	p.ignore = true
	if reconcile(t.Context(), p, z) != "VerifyFailed" {
		t.Fatal("accepted unverified write")
	}
}

func TestEdge(t *testing.T) {
	now := time.Now().UTC()
	obs := func(machine, ip string, age time.Duration) any {
		return map[string]any{"machine": machine, "address": ip, "observedGeneration": int64(2), "observedAt": now.Add(-age).Format(time.RFC3339Nano), "reason": "Resolved"}
	}
	e := &u.Unstructured{Object: map[string]any{
		"metadata": map[string]any{"generation": int64(2)},
		"spec":     map[string]any{"members": []any{map[string]any{"machine": "paris"}, map[string]any{"machine": "berlin"}}},
		"status":   map[string]any{"members": []any{obs("paris", "203.0.113.1", 0), obs("berlin", "2001:db8::1", 0), obs("absent", "192.0.2.3", 0)}},
	}}
	b := &binding{Name: "www.example.com"}
	b.resolveEdge(e, now)
	if len(b.Desired) != 2 || b.Desired[0].Type != "A" || b.Desired[1].Type != "AAAA" {
		t.Fatal(b)
	}
	p := &fakeDNS{}
	z := zone{Bindings: []*binding{b}}
	if reconcile(t.Context(), p, z) != "Ready" || len(p.records) != 2 {
		t.Fatal(p)
	}
	b.Previous, b.Desired = b.Desired, nil
	e.Object["status"] = map[string]any{"members": []any{obs("paris", "203.0.113.2", 0), obs("berlin", "2001:db8::2", 90*time.Second)}}
	b.resolveEdge(e, now)
	if b.Reason != "PartialEdge" || !b.Desired[1].Held {
		t.Fatal(b)
	}
	if reconcile(t.Context(), p, z) != "Ready" {
		t.Fatal(b)
	}
	actual := index(p.records)
	if actual[rrset{b.Name, "A"}].Targets[0] != "203.0.113.2" || actual[rrset{b.Name, "AAAA"}].Targets[0] != "2001:db8::1" {
		t.Fatal(p.records)
	}
	b.Previous, b.Desired = b.Desired, nil
	e.SetGeneration(3)
	b.resolveEdge(e, now)
	if !b.Desired[0].Held {
		t.Fatal("accepted outdated generation")
	}
	// Losing status and a stale observation must not resurrect an address.
	p.records = nil
	reconcile(t.Context(), p, z)
	if len(p.records) > 0 {
		t.Fatal(p.records)
	}
}

func TestDomainSelection(t *testing.T) {
	parent, child := &u.Unstructured{}, &u.Unstructured{}
	all := map[string]*u.Unstructured{"example.co.uk": parent, "api.example.co.uk": child}
	for name, want := range map[string]*u.Unstructured{"example.co.uk": parent, "*.example.co.uk": parent, "_acme-challenge.api.example.co.uk": child, "fakeexample.co.uk": nil} {
		if all[names.Domain(name, all)] != want {
			t.Error(name)
		}
	}
}
