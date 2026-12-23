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
	"github.com/theking90000/chomage/applications/dns/operator/evidence"
	"github.com/theking90000/chomage/applications/dns/operator/plan"
)

const finalizer = "dns.chomage.dev/publication"

type inventory struct {
	zones   []api.DNSZone
	records []api.DNSRecord
	p       plan.Plan
	plan.Snapshot
	observations map[string]observation
	problems     map[string]error
	namespaces   map[string]string
}

func (w writer) observeAll(ctx context.Context, c dynamic.Interface, id string, now time.Time) (*inventory, error) {
	zones, a := list[api.DNSZone](ctx, resource(c, "dnszones"), "DNSZone")
	records, b := list[api.DNSRecord](ctx, resource(c, "dnsrecords"), "DNSRecord")
	i := &inventory{zones: zones, records: records, p: plan.Build(id, zones, records),
		Snapshot:     plan.Snapshot{Bindings: map[string]plan.Binding{}, Sources: map[plan.Key]plan.Source{}, Owned: map[plan.Key]plan.Observation{}, Recovery: map[plan.Key]bool{}, ValidUntil: now.Add(time.Minute)},
		observations: map[string]observation{}, namespaces: map[string]string{}, problems: map[string]error{}}
	if a != nil || b != nil {
		return i, errInventory
	}
	for _, z := range zones {
		if !slices.Contains(z.Finalizers, finalizer) && i.p.Zones[z.Name].Reason != "PublicationPending" {
			continue
		}
		uid := string(z.UID)
		if err := i.zone(ctx, c, id, z, now, w); err != nil {
			i.problems[uid] = err
		}
	}
	return i, nil
}

func (i *inventory) zone(ctx context.Context, c dynamic.Interface, id string, z api.DNSZone, now time.Time, w writer) error {
	uid := string(z.UID)

	want := evidence.Zone{InstallationID: id, Provider: z.Spec.Provider, Domain: z.Spec.Domain, ZoneID: z.Spec.ZoneID}
	o, err := w.observe(ctx, want, z.Spec.Key)
	if err != nil || z.Status.ZoneID != "" && z.Status.ZoneID != o.Zone.ZoneID || z.Status.OwnerID != "" && z.Status.OwnerID != o.Zone.OwnerID() {
		if slices.Contains(z.Finalizers, finalizer) {
			i.MissingSources = true
		}
		if err != nil {
			return err
		}
		return errConflict
	}
	i.observations[uid] = o
	b := plan.Binding{Zone: o.Zone, Generation: z.Generation, ValidUntil: now.Add(30 * time.Second)}
	ns, err := sourceNamespace(ctx, c, o.Zone)
	if err != nil {
		i.MissingSources = true
		return err
	}
	i.namespaces[uid] = ns
	src, err := listSources(ctx, c, b.Zone, uid)
	if err != nil {
		i.MissingSources = true
		return err
	}
	maps.Copy(i.Sources, src)
	keys := map[plan.Key]bool{}
	for k := range src {
		keys[k] = true
	}
	for k := range i.p.Sets {
		if k.ZoneUID == uid {
			keys[k] = true
		}
	}
	for _, r := range i.records {
		if r.DeletionTimestamp != nil && slices.Contains(r.Finalizers, finalizer) {
			if selected := plan.SelectedZone(i.zones, r); selected != nil && selected.UID == z.UID {
				keys[plan.Key{ZoneUID: uid, Domain: r.Spec.Domain, Type: r.Spec.Type}] = true
			}
		}
	}
	owned, err := o.compare(keys, src)
	if err != nil {
		return err
	}
	for k, data := range owned {
		if data.UID == "" && len(data.Targets) > 0 {
			if !slices.Equal(data.Targets, plan.Targets(i.p.Sets[k])) {
				return errConflict
			}
			i.Recovery[k] = true
		}
	}
	i.Bindings[uid] = b
	maps.Copy(i.Owned, owned)
	return nil
}

func (i *inventory) referenced(z api.DNSZone) bool {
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

func (i *inventory) publishable(k plan.Key, src plan.Source, now time.Time) bool {
	uid := k.ZoneUID
	if !plan.UniqueBinding(uid, i.p, i.Bindings, now) {
		return false
	}
	for k := range i.Recovery {
		if k.ZoneUID == uid {
			return false
		}
	}
	records := map[string]api.DNSRecord{}
	for _, r := range i.records {
		records[r.Name] = r
	}
	for _, m := range slices.Concat(src.Active, src.Retiring) {
		r, ok := records[m.Name]
		if !ok || string(r.UID) != m.UID || r.Generation < m.Generation || !slices.Contains(r.Finalizers, finalizer) ||
			r.DeletionTimestamp == nil && (i.p.Records[r.Name].Proposal == nil || plan.ZoneChanged(r, i.p, i.Snapshot)) {
			return false
		}
	}
	data := i.Owned[k]
	if data.Targets == nil || data.UID != src.UID || data.Version != src.Version {
		return false
	}
	if slices.Equal(data.Targets, plan.Targets(src.Active)) {
		return false
	}
	// Do not publish a stale source that became obsolete during a rollout.
	if len(src.Active) > 0 && !slices.ContainsFunc(src.Active, func(m plan.Member) bool { return slices.Contains(i.p.Sets[k], m) }) {
		return false
	}
	return true
}

// Reconcile returns true after a mutation so the caller can promptly reobserve.
// Refresh all inputs just before a write. The target's own UID and resource
// version are checked again by the API server. A new pass follows any outcome.
func Reconcile(ctx context.Context, c dynamic.Interface, id string, now time.Time) (bool, error) {
	return externalDNS.reconcile(ctx, c, id, now)
}

func (w writer) reconcile(ctx context.Context, c dynamic.Interface, id string, now time.Time) (bool, error) {
	start := time.Now()
	i, err := w.observeAll(ctx, c, id, now)
	if err != nil {
		return false, errors.Join(err, i.report(ctx, c, now, true))
	}
	check := func() error {
		fresh, err := w.observeAll(ctx, c, id, now)
		if err != nil || !reflect.DeepEqual(i, fresh) {
			return errInventory
		}
		for _, b := range fresh.Bindings {
			if !now.Add(time.Since(start)).Before(b.ValidUntil) {
				return errEvidence
			}
		}
		return nil
	}
	zc := resource(c, "dnszones")
	for _, z := range i.zones {
		uid := string(z.UID)

		if !slices.Contains(z.Finalizers, finalizer) {
			if _, ok := i.observations[uid]; ok && z.DeletionTimestamp == nil {
				if err := check(); err != nil {
					return false, err
				}
				return true, changeFinalizer(ctx, zc, z.ObjectMeta, true)
			}
			continue
		}
		if i.problems[uid] == errNamespace {
			if err := check(); err != nil {
				return false, err
			}
			return true, createNamespace(ctx, c, i.observations[uid].Zone)
		}
		if z.DeletionTimestamp != nil && !i.referenced(z) && (i.problems[uid] == nil || z.Status.OwnerID == "") {
			if err := check(); err != nil {
				return false, err
			}
			return true, changeFinalizer(ctx, zc, z.ObjectMeta, false)
		}
		// Pin the full provider identity before creating the first child.
		if _, ok := i.Bindings[uid]; ok && z.Status.OwnerID == "" && z.DeletionTimestamp == nil && plan.UniqueBinding(uid, i.p, i.Bindings, now) {
			if err := check(); err != nil {
				return false, err
			}
			return true, i.report(ctx, c, now, false)
		}
	}
	d := plan.Compare(id, i.zones, i.records, i.Snapshot, now)
	switch d.Action {
	case "Protect", "Release":
		for _, r := range i.records {
			if string(r.UID) == d.UID && r.ResourceVersion == d.Version {
				if err := check(); err != nil {
					return false, err
				}
				return true, changeFinalizer(ctx, resource(c, "dnsrecords"), r.ObjectMeta, d.Action == "Protect")
			}
		}
		return false, errInventory
	case "Create", "Replace", "Delete", "Acknowledge":
		if err := check(); err != nil {
			return false, err
		}
		return true, applySource(ctx, c, i.Bindings[d.Key.ZoneUID].Zone, d)
	}
	for _, z := range i.zones {
		uid := string(z.UID)
		for k, src := range i.Sources {
			if k.ZoneUID != uid || !i.publishable(k, src, now) {
				continue
			}
			if err := check(); err != nil {
				return false, err
			}
			err := w.publish(ctx, z.Spec.Key, i.observations[uid], k, i.Owned[k].Targets, plan.Targets(src.Active))
			if err != nil {
				i.problems[uid] = err
				return false, errors.Join(err, i.report(ctx, c, now.Add(time.Since(start)), false))
			}
			return true, nil
		}
	}
	return false, i.report(ctx, c, now.Add(time.Since(start)), false)
}
