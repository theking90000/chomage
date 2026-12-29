package main

import (
	"context"
	"slices"
	"strings"

	"sigs.k8s.io/external-dns/endpoint"
	"sigs.k8s.io/external-dns/plan"
	"sigs.k8s.io/external-dns/provider"
)

type rrset struct{ name, kind string }
type inventory map[rrset]*endpoint.Endpoint

func index(records []*endpoint.Endpoint) inventory {
	out := inventory{}
	for _, ep := range records {
		k := rrset{strings.ToLower(strings.TrimSuffix(ep.DNSName, ".")), ep.RecordType}
		// Never combine distinct routing policies or edit aliases as literal IPs.
		if _, duplicate := out[k]; duplicate || ep.SetIdentifier != "" || ep.GetAliasProperty() == endpoint.AliasTrue {
			out[k] = nil
		} else {
			out[k] = ep
		}
	}
	return out
}

func reconcile(ctx context.Context, p provider.Provider, z zone) string {
	current, err := p.Records(ctx)
	if err != nil {
		return "ReadFailed"
	}
	before := index(current)
	hosts := map[string][]*binding{}
	for _, b := range z.Bindings {
		hosts[b.Name] = append(hosts[b.Name], b)
	}
	changes := &plan.Changes{}
	expected := inventory{}
	for name, group := range hosts {
		sets, reason := mergeHost(name, group, before, p, z.Provider)
		if reason != "" {
			for _, b := range group {
				if b.Reason == "Published" || b.Reason == "PartialEdge" {
					b.Reason = reason
				}
			}
			continue
		}
		for k, next := range sets {
			old := before[k]
			if same(old, next) {
				continue
			}
			expected[k] = next
			switch {
			case old == nil:
				changes.Create = append(changes.Create, next)
			case next == nil:
				changes.Delete = append(changes.Delete, old)
			default:
				if z.Provider == "cloudflare" {
					// The Cloudflare driver rewrites even unchanged targets in an update.
					// Keep unrelated comments, proxy settings and TTLs out of its batch.
					old, next = cloudflareDelta(old, next)
				}
				changes.UpdateOld = append(changes.UpdateOld, old)
				changes.UpdateNew = append(changes.UpdateNew, next)
			}
		}
	}
	if len(expected) == 0 {
		return "Ready"
	}
	if err := p.ApplyChanges(ctx, changes); err != nil {
		return "ApplyFailed"
	}
	actual, err := p.Records(ctx)
	if err != nil {
		return "VerifyFailed"
	}
	after := index(actual)
	for k, want := range expected {
		got, exists := after[k]
		if exists != (want != nil) || !same(got, want) {
			return "VerifyFailed"
		}
	}
	return "Ready"
}

func same(a, b *endpoint.Endpoint) bool {
	if a == nil || b == nil {
		return a == b
	}
	if b.RecordTTL != 0 && a.RecordTTL != b.RecordTTL {
		return false
	}
	x, y := slices.Clone(a.Targets), slices.Clone(b.Targets)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(x, y)
}

func cloudflareDelta(a, b *endpoint.Endpoint) (*endpoint.Endpoint, *endpoint.Endpoint) {
	if a.RecordTTL != b.RecordTTL {
		return a, b
	}
	old, next := a.DeepCopy(), b.DeepCopy()
	old.Targets = slices.DeleteFunc(old.Targets, func(v string) bool { return slices.Contains(b.Targets, v) })
	next.Targets = slices.DeleteFunc(next.Targets, func(v string) bool { return slices.Contains(a.Targets, v) })
	return old, next
}

// Group by hostname first so a CNAME conflict blocks the entire name.
// Absent bindings never enter this loop and thus never authorize removal.
func mergeHost(name string, group []*binding, current inventory, p provider.Provider, driver string) (inventory, string) {
	kinds := map[string]bool{}
	for _, b := range group {
		if b.Reason != "Published" && b.Reason != "PartialEdge" {
			continue
		}
		for _, r := range b.Desired {
			kinds[r.Type] = true
		}
		for _, r := range b.Previous {
			if r.Owned {
				kinds[r.Type] = true
			}
		}
	}
	sets := inventory{}
	for kind := range kinds {
		k := rrset{name, kind}
		old, exists := current[k]
		if exists && old == nil {
			return nil, "AmbiguousRecordSet"
		}
		next, reason := mergeSet(k, group, old, driver)
		if reason != "" {
			return nil, reason
		}
		if next != nil && !same(old, next) {
			adjusted, err := p.AdjustEndpoints([]*endpoint.Endpoint{next.DeepCopy()})
			if err != nil || len(adjusted) != 1 || adjusted[0].DNSName != name || adjusted[0].RecordType != kind || !same(adjusted[0], next) {
				return nil, "UnsupportedRecord"
			}
			next = adjusted[0]
		}
		sets[k] = next
	}
	// Only surviving sets conflict. Include untouched and ambiguous sets
	// while allowing a fully owned type to be replaced in the same batch.
	for k := range current {
		if k.name == name {
			kinds[k.kind] = true
		}
	}
	for k, next := range sets {
		if next == nil {
			delete(kinds, k.kind)
		}
	}
	if kinds["CNAME"] && len(kinds) > 1 {
		return nil, "CNAMEConflict"
	}
	return sets, ""
}

func mergeSet(k rrset, group []*binding, old *endpoint.Endpoint, driver string) (*endpoint.Endpoint, string) {
	owned := map[string]bool{}
	required := map[string]bool{}
	var ttl endpoint.TTL
	for _, b := range group {
		active := b.Reason == "Published" || b.Reason == "PartialEdge"
		for _, r := range b.Previous {
			if r.Type != k.kind {
				continue
			}
			if !active {
				required[r.Value] = true
			} else if r.Owned {
				owned[r.Value] = true
			}
		}
		for _, r := range b.Desired {
			if r.Type != k.kind {
				continue
			}
			required[r.Value] = true
			if b.TTL != 0 && !r.Held {
				if ttl != 0 && ttl != endpoint.TTL(b.TTL) {
					return nil, "TTLConflict"
				}
				ttl = endpoint.TTL(b.TTL)
			}
		}
	}
	next := endpoint.NewEndpoint(k.name, k.kind)
	if old != nil {
		next = old.DeepCopy()
		next.Targets = nil
		for _, v := range old.Targets {
			if ttl != 0 && ttl != old.RecordTTL {
				if !owned[v] {
					return nil, "TTLConflict"
				}
				// OVH only updates the TTL of targets it replaces.
				if driver == "ovh" && required[v] {
					return nil, "UnsupportedTTLChange"
				}
			}
			if !owned[v] || required[v] {
				next.Targets = append(next.Targets, v)
			}
		}
	}
	if ttl != 0 {
		next.RecordTTL = ttl
	}
	for _, b := range group {
		for i := range b.Desired {
			r := &b.Desired[i]
			if r.Type != k.kind || r.Held {
				continue
			}
			r.Owned = owned[r.Value] || old == nil || !slices.Contains(old.Targets, r.Value)
			if !slices.Contains(next.Targets, r.Value) {
				next.Targets = append(next.Targets, r.Value)
			}
		}
	}
	if len(next.Targets) == 0 {
		return nil, ""
	}
	if k.kind == "CNAME" && len(next.Targets) > 1 {
		return nil, "CNAMEConflict"
	}
	return next, ""
}
