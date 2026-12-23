package operator

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"

	"github.com/theking90000/chomage/applications/dns/api"
	"github.com/theking90000/chomage/applications/dns/plan"
)

const finalizer = "dns.chomage.dev/publication"
const permitKey = "dns.chomage.dev/permit"

type inventory struct {
	zones   []api.DNSZone
	records []api.DNSRecord
	p       plan.Plan
	plan.Snapshot
	workloads map[string]*unstructured.Unstructured
	problems  map[string]error
	permits   map[string]permit
}

func observe(ctx context.Context, c dynamic.Interface, id string, now time.Time) (*inventory, error) {
	zones, a := list[api.DNSZone](ctx, resource(c, "dnszones"), "DNSZone")
	records, b := list[api.DNSRecord](ctx, resource(c, "dnsrecords"), "DNSRecord")
	i := &inventory{zones: zones, records: records, p: plan.Build(id, zones, records),
		Snapshot:  plan.Snapshot{Bindings: map[string]plan.Binding{}, Sources: map[plan.Key]plan.Source{}, Owned: map[plan.Key]plan.Observation{}, Recovery: map[plan.Key]bool{}, ValidUntil: now.Add(time.Minute)},
		workloads: map[string]*unstructured.Unstructured{}, problems: map[string]error{}, permits: map[string]permit{}}
	if a != nil || b != nil {
		return i, errInventory
	}
	for _, z := range zones {
		if !slices.Contains(z.Finalizers, finalizer) {
			continue
		}
		uid := string(z.UID)
		if err := i.zone(ctx, c, id, z, now); err != nil {
			i.problems[uid] = err
		}
	}
	return i, nil
}

func (i *inventory) zone(ctx context.Context, c dynamic.Interface, id string, z api.DNSZone, now time.Time) error {
	uid := string(z.UID)
	w, err := readWriter(ctx, c, id, z)
	if err != nil {
		i.MissingSources = true
		return err
	}
	i.workloads[uid] = w
	if w == nil {
		if z.Status.ZoneID != "" {
			i.MissingSources = true
		}
		return errWriter
	}
	b, err := writerBinding(w, id, z, now)
	if err != nil || z.Status.ZoneID != "" && z.Status.ZoneID != b.Zone.ZoneID {
		i.MissingSources = true
		return errWriter
	}
	src, err := listSources(ctx, c, b.Zone, uid)
	if err != nil {
		i.MissingSources = true
		return err
	}
	maps.Copy(i.Sources, src)
	o, err := observationFor(w, b, src, now)
	if err != nil {
		return err
	}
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
	if !recoverable(o, i.p, owned, src, w) {
		return errConflict
	}
	for k, data := range owned {
		if data.UID == "" && len(data.Targets) > 0 {
			i.Recovery[k] = true
		}
	}
	b.ValidUntil = o.ValidUntil
	i.Bindings[uid] = b
	maps.Copy(i.Owned, owned)
	i.permits[uid] = o.permit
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

func (i *inventory) syncNeeded(uid string, now time.Time) bool {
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
	changed := false
	for k, src := range i.Sources {
		if k.ZoneUID != uid {
			continue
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
		if !slices.Equal(data.Targets, plan.Targets(src.Active)) {
			// Do not publish a stale source that became obsolete during a rollout.
			if len(src.Active) > 0 && !slices.ContainsFunc(src.Active, func(m plan.Member) bool { return slices.Contains(i.p.Sets[k], m) }) {
				return false
			}
			changed = true
		}
	}
	return changed
}

func (i *inventory) permitFor(uid string, now time.Time) string {
	if !i.syncNeeded(uid, now) {
		return ""
	}
	raw, _ := json.Marshal(i.permits[uid])
	return string(raw)
}

func setPermit(ctx context.Context, c dynamic.Interface, w *unstructured.Unstructured, value string) error {
	annotations := w.GetAnnotations()
	if annotations == nil {
		annotations = map[string]string{}
	}
	if value == "" {
		delete(annotations, permitKey)
	} else {
		annotations[permitKey] = value
	}
	body, _ := json.Marshal([]map[string]any{
		{"op": "test", "path": "/metadata/uid", "value": w.GetUID()},
		{"op": "test", "path": "/metadata/resourceVersion", "value": w.GetResourceVersion()},
		{"op": "add", "path": "/metadata/annotations", "value": annotations},
	})
	saved, err := c.Resource(writerGVR).Namespace(api.Namespace).Patch(ctx, w.GetName(), types.JSONPatchType, body, metav1.PatchOptions{})
	if err != nil || saved.GetUID() != w.GetUID() || saved.GetAnnotations()[permitKey] != value {
		return errWriter
	}
	return nil
}

// Reconcile returns true after a mutation so the caller can promptly reobserve.
// Refresh all inputs just before a write. The target's own UID and resource
// version are checked again by the API server. A new pass follows any outcome.
func Reconcile(ctx context.Context, c dynamic.Interface, id string, now time.Time) (bool, error) {
	start := time.Now()
	i, err := observe(ctx, c, id, now)
	if err != nil {
		return false, errors.Join(err, i.report(ctx, c, now, true))
	}
	check := func() error {
		fresh, err := observe(ctx, c, id, now)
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
	var problem error
	for _, z := range i.zones {
		uid := string(z.UID)
		if !slices.Contains(z.Finalizers, finalizer) {
			if z.DeletionTimestamp == nil && i.p.Zones[z.Name].Reason == "PublicationPending" {
				if err := check(); err != nil {
					return false, err
				}
				return true, changeFinalizer(ctx, zc, z.ObjectMeta, true)
			}
			continue
		}
		w, known := i.workloads[uid]
		if !known {
			problem = errWriter
			continue
		}
		if w != nil && w.GetAnnotations()[permitKey] != "" && i.permitFor(uid, now) == "" {
			if err := check(); err != nil {
				return false, err
			}
			return true, setPermit(ctx, c, w, "")
		}
		if z.DeletionTimestamp != nil && !i.referenced(z) {
			if w == nil {
				if err := check(); err != nil {
					return false, err
				}
				return true, changeFinalizer(ctx, zc, z.ObjectMeta, false)
			}
			// Retiring an unused writer does not publish or remove records.
			// Requiring uniqueness here would deadlock duplicate bindings.
			if i.problems[uid] == nil {
				if err := check(); err != nil {
					return false, err
				}
				_, err := writer(ctx, c, id, z, true, w)
				return true, err
			}
		}
		if i.problems[uid] == errWriter && (w != nil || z.DeletionTimestamp == nil) {
			if err := check(); err != nil {
				return false, err
			}
			current, err := writer(ctx, c, id, z, false)
			if err != nil {
				problem = err
				continue
			}
			if current == nil {
				return true, nil
			}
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
		if w := i.workloads[uid]; w != nil {
			if value := i.permitFor(uid, now); value != "" && value != w.GetAnnotations()[permitKey] {
				if err := check(); err != nil {
					return false, err
				}
				return true, setPermit(ctx, c, w, value)
			}
		}
	}
	return false, errors.Join(problem, i.report(ctx, c, now.Add(time.Since(start)), false))
}
