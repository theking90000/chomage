package main

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"

	"github.com/theking90000/chomage/applications/dns/api"
	"github.com/theking90000/chomage/applications/dns/operator/plan"
)

const finalizer = "dns.chomage.dev/publication"

type controller struct {
	namespace, installationID string

	// #76 is still open. A DNSEndpoint generation acknowledges a source
	// read only. Never infer provider ownership or absence from it.
	evidence func(context.Context, []api.DNSZone, []api.DNSRecord) (plan.Snapshot, error)
}

type inventory struct {
	namespace string
	zones     []api.DNSZone
	records   []api.DNSRecord
	p         plan.Plan
	plan.Snapshot
}

func (d controller) observe(ctx context.Context, c dynamic.Interface, now time.Time) (*inventory, error) {
	ns := d.namespace
	zones, a := list[api.DNSZone](ctx, resource(c, ns, "dnszones"), ns, "DNSZone")
	records, b := list[api.DNSRecord](ctx, resource(c, ns, "dnsrecords"), ns, "DNSRecord")
	i := &inventory{namespace: ns, zones: zones, records: records, p: plan.Build(d.installationID, zones, records)}
	if a != nil || b != nil {
		return i, errInventory
	}
	if d.evidence == nil {
		return i, nil
	}
	snapshot, err := d.evidence(ctx, zones, records)
	if err != nil {
		return i, errInventory
	}
	if !now.Before(snapshot.ValidUntil) || snapshot.Owned == nil {
		return i, nil
	}
	snapshot.Bindings = maps.Clone(snapshot.Bindings)
	snapshot.Sources = map[plan.Key]plan.Source{}
	for _, z := range zones {
		uid := string(z.UID)
		binding, ok := snapshot.Bindings[uid]
		if !ok {
			if slices.Contains(z.Finalizers, finalizer) {
				snapshot.MissingSources = true
			}
			continue
		}
		if binding.Zone.Namespace() == ns || !binding.Current(z, d.installationID, now) || z.Status.ZoneID != "" && z.Status.ZoneID != binding.Zone.ZoneID {
			return i, errInventory
		}
		if snapshot.ValidUntil.Before(binding.ValidUntil) {
			binding.ValidUntil = snapshot.ValidUntil
			snapshot.Bindings[uid] = binding
		}
		sources, err := listSources(ctx, c, binding.Zone, uid)
		if err != nil {
			return i, errSource
		}
		maps.Copy(snapshot.Sources, sources)
	}
	i.Snapshot = snapshot
	return i, nil
}

func (i *inventory) referenced(z api.DNSZone) bool {
	for k, observation := range i.Owned {
		if k.ZoneUID == string(z.UID) && (observation.Targets == nil || len(observation.Targets) != 0) {
			return true
		}
	}
	for k := range i.Sources {
		if k.ZoneUID == string(z.UID) {
			return true
		}
	}
	for _, r := range i.records {
		selected := plan.SelectedZone(i.zones, r)
		if r.Spec.Zone == z.Name || selected != nil && selected.UID == z.UID || r.Status.Zone != nil && r.Status.Zone.UID == string(z.UID) {
			return true
		}
	}
	return false
}

func changeFinalizer(ctx context.Context, c dynamic.ResourceInterface, m metav1.ObjectMeta, add bool) error {
	fs := slices.Clone(m.Finalizers)
	if add {
		fs = append(fs, finalizer)
	} else {
		fs = slices.DeleteFunc(fs, func(f string) bool { return f == finalizer })
	}
	patch, _ := json.Marshal([]map[string]any{
		{"op": "test", "path": "/metadata/uid", "value": m.UID},
		{"op": "test", "path": "/metadata/resourceVersion", "value": m.ResourceVersion},
		{"op": "add", "path": "/metadata/finalizers", "value": fs},
	})
	obj, err := c.Patch(ctx, m.Name, types.JSONPatchType, patch, metav1.PatchOptions{})
	if err != nil || obj.GetUID() != m.UID || !slices.Equal(obj.GetFinalizers(), fs) || add && obj.GetDeletionTimestamp() != nil {
		return errInventory
	}
	return nil
}

// DNS writes only declarations' status and finalizers and scoped
// DNSEndpoints. ExternalDNS owns every provider mutation and registry TXT.
func (d controller) reconcile(ctx context.Context, c dynamic.Interface, now time.Time) (bool, error) {
	start := time.Now()
	i, err := d.observe(ctx, c, now)
	if err != nil {
		return false, errors.Join(err, i.report(ctx, c, now, true))
	}
	if i.Bindings == nil {
		return false, i.report(ctx, c, now, false)
	}
	check := func() error {
		fresh, err := d.observe(ctx, c, now)
		at := now.Add(time.Since(start))
		if err != nil || !reflect.DeepEqual(i, fresh) || !at.Before(fresh.ValidUntil) {
			return errInventory
		}
		for _, b := range fresh.Bindings {
			if !at.Before(b.ValidUntil) {
				return errInventory
			}
		}
		return nil
	}
	for _, z := range i.zones {
		uid := string(z.UID)
		if !plan.UniqueBinding(uid, i.p, i.Bindings, now) {
			continue
		}
		protected := slices.Contains(z.Finalizers, finalizer)
		if !protected && z.DeletionTimestamp == nil || protected && z.DeletionTimestamp != nil && !i.MissingSources && !i.referenced(z) {
			if err := check(); err != nil {
				return false, err
			}
			return true, changeFinalizer(ctx, resource(c, d.namespace, "dnszones"), z.ObjectMeta, !protected)
		}
	}
	diff := plan.Compare(d.installationID, i.zones, i.records, i.Snapshot, now)
	switch diff.Action {
	case "Protect", "Release":
		for _, r := range i.records {
			if string(r.UID) == diff.UID && r.ResourceVersion == diff.Version {
				if err := check(); err != nil {
					return false, err
				}
				return true, changeFinalizer(ctx, resource(c, d.namespace, "dnsrecords"), r.ObjectMeta, diff.Action == "Protect")
			}
		}
		return false, errInventory
	case "Create", "Replace", "Delete", "Acknowledge":
		if err := check(); err != nil {
			return false, err
		}
		return true, applySource(ctx, c, i.Bindings[diff.Key.ZoneUID].Zone, diff)
	}
	return false, i.report(ctx, c, now.Add(time.Since(start)), false)
}
