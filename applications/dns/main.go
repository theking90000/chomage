// DNS publishes contributions from DNSBindings through ExternalDNS.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"reflect"
	"slices"
	"syscall"
	"time"

	"github.com/theking90000/chomage/applications/dns/names"
	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/controller"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

const cleanup = "dns.chomage.dev/cleanup"

var (
	domains  = schema.GroupVersionResource{Group: "dns.chomage.dev", Version: "v1", Resource: "domains"}
	bindings = schema.GroupVersionResource{Group: "dns.chomage.dev", Version: "v1", Resource: "dnsbindings"}
	edges    = schema.GroupVersionResource{Group: "edge.chomage.dev", Version: "v1", Resource: "edges"}
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "provider" {
		worker()
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	client, watches, err := controller.InCluster(30 * time.Second)
	if err != nil {
		log.Fatal(err)
	}
	if err := dnsController.Run(ctx, reconciler{client, runProvider}, watches); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}

var dnsController = controller.Config{
	Interval: 30 * time.Second,
	Timeout:  10 * time.Minute,
	Watches: []controller.Watch{
		{Resource: domains, GenerationOnly: true},
		{Resource: bindings, GenerationOnly: true},
		// The addresses we publish change in Edge status, independently of spec.
		{Resource: edges},
	},
}

type reconciler struct {
	client dynamic.Interface
	run    func(context.Context, zone) string
}

type zone struct {
	Name, Provider, Credential string
	Bindings                   []*binding
}

type binding struct {
	Name              string
	TTL               int64
	Previous, Desired []record
	Reason            string
}

type record struct {
	Type    string `json:"type"`
	Value   string `json:"value"`
	Machine string `json:"machine,omitempty"`
	Owned   bool   `json:"owned"`
	Held    bool   `json:"held,omitempty"`
}

func field(obj *u.Unstructured, path ...string) string {
	s, _, _ := u.NestedString(obj.Object, path...)
	return s
}

func (c reconciler) Reconcile(ctx context.Context) (base.Result, error) {
	ds, err := c.client.Resource(domains).List(ctx, metav1.ListOptions{})
	if err != nil {
		return base.Result{}, err
	}
	bs, err := c.client.Resource(bindings).List(ctx, metav1.ListOptions{})
	if err != nil {
		return base.Result{}, err
	}
	all := map[string]*u.Unstructured{}
	for i := range ds.Items {
		d := &ds.Items[i]
		all[d.GetName()] = d
	}
	pending := false
	byDomain := map[string][]*u.Unstructured{}
	var failures []error
	for i := range bs.Items {
		obj := &bs.Items[i]
		finalizing := slices.Contains(obj.GetFinalizers(), cleanup)
		if obj.GetDeletionTimestamp() != nil && !finalizing {
			continue
		}
		name := hostname(obj)
		d := all[names.Domain(name, all)]
		if d == nil || d.GetDeletionTimestamp() != nil {
			failures = append(failures, c.status(ctx, bindings, obj, "DomainUnavailable", nil))
			continue
		}
		// Only opt-in TXT bindings authorize withdrawal. Install the finalizer
		// before the first provider write and re-read on the next pass.
		if !finalizing && obj.GetAnnotations()[cleanup] == "true" && field(obj, "spec", "record", "type") == "TXT" {
			obj.SetFinalizers(append(obj.GetFinalizers(), cleanup))
			if _, err := c.client.Resource(bindings).Update(ctx, obj, metav1.UpdateOptions{}); err != nil {
				failures = append(failures, err)
			} else {
				pending = true
			}
			continue
		}
		byDomain[d.GetName()] = append(byDomain[d.GetName()], obj)
	}
	for name, d := range all {
		if d.GetDeletionTimestamp() != nil {
			continue
		}
		failures = append(failures, c.syncDomain(ctx, d, byDomain[name]))
	}
	if err := errors.Join(failures...); err != nil {
		return base.Result{}, err
	}
	if pending {
		return base.Result{State: base.Pending}, nil
	}
	for _, list := range []*u.UnstructuredList{ds, bs} {
		for i := range list.Items {
			obj := &list.Items[i]
			if obj.GetDeletionTimestamp() != nil {
				if list == bs && slices.Contains(obj.GetFinalizers(), cleanup) {
					return base.Result{State: base.Blocked, Message: "DNSBinding/" + obj.GetName() + ": " + field(obj, "status", "reason")}, nil
				}
				continue
			}
			reason := field(obj, "status", "reason")
			if reason != "Ready" && reason != "Published" {
				return base.Result{State: base.Blocked, Message: fmt.Sprintf("%s/%s: %s", obj.GetKind(), obj.GetName(), reason)}, nil
			}
		}
	}
	return base.Result{State: base.Converged}, nil
}

func hostname(obj *u.Unstructured) string {
	return names.Canonical(field(obj, "spec", "name"))
}

// Preserve the last verified contributions across failed reads and writes.
func (c reconciler) status(ctx context.Context, gvr schema.GroupVersionResource, obj *u.Unstructured, reason string, verified map[string]any) error {
	old, _, _ := u.NestedMap(obj.Object, "status")
	if verified == nil {
		verified, _, _ = u.NestedMap(obj.Object, "status")
	}
	if verified == nil {
		verified = map[string]any{}
	}
	verified["reason"] = reason
	verified["observedGeneration"] = obj.GetGeneration()
	if reflect.DeepEqual(old, verified) {
		return nil
	}
	obj.Object["status"] = verified
	if _, err := c.client.Resource(gvr).UpdateStatus(ctx, obj, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("update %s/%s status: %w", gvr.Resource, obj.GetName(), err)
	}
	return nil
}

func (c reconciler) syncDomain(ctx context.Context, d *u.Unstructured, objects []*u.Unstructured) error {
	var failures []error
	name := d.GetName()
	z := zone{Name: name, Provider: field(d, "spec", "provider"), Credential: field(d, "spec", "credentials")}
	cache := map[string]*u.Unstructured{}
	for _, obj := range objects {
		b := &binding{Name: hostname(obj), Reason: "Published"}
		b.TTL, _, _ = u.NestedInt64(obj.Object, "spec", "ttl")
		generation, _, _ := u.NestedInt64(obj.Object, "status", "domainGeneration")
		if field(obj, "status", "name") == b.Name && field(obj, "status", "domainUID") == string(d.GetUID()) && generation == d.GetGeneration() {
			records, _, _ := u.NestedSlice(obj.Object, "status", "records")
			data, _ := json.Marshal(records)
			if json.Unmarshal(data, &b.Previous) != nil {
				b.Previous = nil
			}
		}
		if obj.GetDeletionTimestamp() != nil {
			// Leave Desired empty. The normal merge preserves unowned values and
			// values still required by other bindings in this record set.
			if field(obj, "status", "domainUID") != "" && b.Previous == nil {
				b.Reason = "OwnershipUnknown"
			}
			if field(obj, "spec", "record", "type") != "TXT" || slices.ContainsFunc(b.Previous, func(r record) bool { return r.Type != "TXT" }) {
				b.Reason = "OwnershipUnknown"
			}
		} else if edge := field(obj, "spec", "edge"); edge != "" {
			if _, ok := cache[edge]; !ok {
				e, err := c.client.Resource(edges).Get(ctx, edge, metav1.GetOptions{})
				if err != nil {
					e = nil
				}
				cache[edge] = e
			}
			b.resolveEdge(cache[edge], time.Now())
		} else {
			b.resolveRecord(z.Provider, field(obj, "spec", "record", "type"), field(obj, "spec", "record", "value"))
		}
		z.Bindings = append(z.Bindings, b)
	}
	reason := c.run(ctx, z)
	failures = append(failures, c.status(ctx, domains, d, reason, nil))
	for i, b := range z.Bindings {
		var verified map[string]any
		if reason != "Ready" {
			b.Reason = reason
		} else if obj := objects[i]; obj.GetDeletionTimestamp() != nil && b.Reason == "Published" {
			obj.SetFinalizers(slices.DeleteFunc(obj.GetFinalizers(), func(f string) bool { return f == cleanup }))
			_, err := c.client.Resource(bindings).Update(ctx, obj, metav1.UpdateOptions{})
			failures = append(failures, err)
			continue
		} else if b.Reason == "Published" || b.Reason == "PartialEdge" {
			for j := range b.Desired {
				b.Desired[j].Held = false
			}
			raw, _ := json.Marshal(b.Desired)
			records := []any{}
			if len(b.Desired) > 0 {
				_ = json.Unmarshal(raw, &records)
			}
			verified = map[string]any{"domain": name, "domainUID": string(d.GetUID()), "domainGeneration": d.GetGeneration(), "name": b.Name, "records": records}
		}
		failures = append(failures, c.status(ctx, bindings, objects[i], b.Reason, verified))
	}
	return errors.Join(failures...)
}
