// Package operator observes the two public APIs. Its only effect is a
// conditional patch to the status subresource of a declaration it just read.
package operator

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"

	"github.com/theking90000/chomage/applications/dns/api"
	"github.com/theking90000/chomage/applications/dns/plan"
)

var (
	errInventory = errors.New("incomplete DNS inventory")
	errStatus    = errors.New("status update failed or changed")
)

func resource(c dynamic.Interface, plural string) dynamic.ResourceInterface {
	return c.Resource(schema.GroupVersionResource{Group: api.Group, Version: api.Version, Resource: plural}).Namespace(api.Namespace)
}

func list[T any](ctx context.Context, c dynamic.ResourceInterface, kind string) ([]T, error) {
	page, err := c.List(ctx, metav1.ListOptions{})
	if err != nil || page.GetAPIVersion() != api.Group+"/"+api.Version || page.GetKind() != kind+"List" ||
		page.GetResourceVersion() == "" || page.GetContinue() != "" ||
		page.GetRemainingItemCount() != nil && *page.GetRemainingItemCount() != 0 {
		return nil, errInventory
	}
	items := make([]T, len(page.Items))
	for i, item := range page.Items {
		if item.GetAPIVersion() != page.GetAPIVersion() || item.GetKind() != kind || item.GetNamespace() != api.Namespace ||
			item.GetName() == "" || item.GetGeneration() < 1 || item.GetUID() == "" || item.GetResourceVersion() == "" ||
			runtime.DefaultUnstructuredConverter.FromUnstructured(item.Object, &items[i]) != nil {
			return nil, errInventory
		}
	}
	return items, nil
}

func report(ctx context.Context, c dynamic.ResourceInterface, obj metav1.ObjectMeta, current api.Status, f plan.Finding, now time.Time) error {
	condition := metav1.Condition{Type: "Ready", Status: metav1.ConditionFalse, Reason: f.Reason, Message: f.Message,
		ObservedGeneration: obj.Generation, LastTransitionTime: metav1.NewTime(now.Truncate(time.Second))}
	if f.Reason == plan.Incomplete.Reason {
		condition.Status = metav1.ConditionUnknown
	}
	for _, old := range current.Conditions {
		if old.Type == condition.Type && old.Status == condition.Status && !old.LastTransitionTime.IsZero() {
			condition.LastTransitionTime = old.LastTransitionTime
		}
	}
	desired := api.Status{ObservedGeneration: obj.Generation, Conditions: []metav1.Condition{condition}, Proposal: f.Proposal}
	if reflect.DeepEqual(current, desired) {
		return nil
	}

	patch, err := json.Marshal([]map[string]any{
		{"op": "test", "path": "/metadata/uid", "value": obj.UID},
		{"op": "test", "path": "/metadata/resourceVersion", "value": obj.ResourceVersion},
		{"op": "add", "path": "/status", "value": desired},
	})
	if err != nil {
		return errStatus
	}
	saved, err := c.Patch(ctx, obj.Name, types.JSONPatchType, patch, metav1.PatchOptions{}, "status")
	status, convertErr := runtime.DefaultUnstructuredConverter.ToUnstructured(&desired)
	if err != nil || convertErr != nil || saved.GetUID() != obj.UID || saved.GetGeneration() != obj.Generation ||
		!reflect.DeepEqual(saved.Object["status"], status) {
		return errStatus
	}
	return nil
}

// Reconcile starts from fresh lists on every pass, including after a conflict.
// A failed list makes the peer inventory unknown, never empty.
func Reconcile(ctx context.Context, c dynamic.Interface, installationID string, now time.Time) error {
	zc, rc := resource(c, "dnszones"), resource(c, "dnsrecords")
	zones, zerr := list[api.DNSZone](ctx, zc, "DNSZone")
	records, rerr := list[api.DNSRecord](ctx, rc, "DNSRecord")
	inventoryErr := errors.Join(zerr, rerr)
	var p plan.Plan
	if inventoryErr == nil {
		p = plan.Build(installationID, zones, records)
	}

	var statusErr error
	for _, z := range zones {
		f := p.Zones[z.Name]
		if inventoryErr != nil {
			f = plan.Incomplete
		}
		if err := report(ctx, zc, z.ObjectMeta, z.Status, f, now); err != nil {
			statusErr = err
		}
	}
	for _, r := range records {
		f := p.Records[r.Name]
		if inventoryErr != nil {
			f = plan.Incomplete
		}
		if err := report(ctx, rc, r.ObjectMeta, r.Status, f, now); err != nil {
			statusErr = err
		}
	}
	return errors.Join(inventoryErr, statusErr)
}
