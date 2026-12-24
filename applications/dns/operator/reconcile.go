package main

import (
	"context"
	"encoding/json"
	"errors"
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

	images images
}

type inventory struct {
	namespace string
	zones     []api.DNSZone
	records   []api.DNSRecord
	p         plan.Plan
	plan.Snapshot
}

func (d controller) observe(ctx context.Context, c dynamic.Interface, now time.Time, apply bool) (*inventory, error) {
	ns := d.namespace
	zones, a := list[api.DNSZone](ctx, resource(c, ns, "dnszones"), ns, "DNSZone")
	records, b := list[api.DNSRecord](ctx, resource(c, ns, "dnsrecords"), ns, "DNSRecord")
	i := &inventory{namespace: ns, zones: zones, records: records, p: plan.Build(d.installationID, zones, records)}
	if a != nil || b != nil {
		return i, errInventory
	}
	if d.images.external == "" || d.images.verifier == "" || d.images.namespace == "" {
		return i, nil
	}
	return i, d.publication(ctx, c, i, now, apply)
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

// Only ExternalDNS mutates provider records and registry TXT markers.
func (d controller) reconcile(ctx context.Context, c dynamic.Interface, now time.Time) (bool, error) {
	start := time.Now()
	i, err := d.observe(ctx, c, now, true)
	if err != nil {
		return false, errors.Join(err, i.report(ctx, c, now, true))
	}
	if i.Bindings == nil {
		return false, i.report(ctx, c, now, false)
	}
	check := func() error {
		fresh, err := d.observe(ctx, c, now, false)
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
