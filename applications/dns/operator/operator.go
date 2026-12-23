// Package operator reconciles DNS declarations against protected writer sources and live provider observations.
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

func report(ctx context.Context, c dynamic.ResourceInterface, obj metav1.ObjectMeta, current api.Status, f plan.Finding, zone *api.ZoneReference, ownerID string, until time.Time, now time.Time) error {
	condition := metav1.Condition{Type: "Ready", Status: metav1.ConditionFalse, Reason: f.Reason, Message: f.Message,
		ObservedGeneration: obj.Generation, LastTransitionTime: metav1.NewTime(now.Truncate(time.Second))}
	if !until.IsZero() && now.Before(until) {
		condition.Status = metav1.ConditionTrue
	} else if f.Reason == plan.Incomplete.Reason || f.Reason == "EvidenceUnavailable" {
		condition.Status = metav1.ConditionUnknown
	}
	for _, old := range current.Conditions {
		if old.Type == condition.Type && old.Status == condition.Status && !old.LastTransitionTime.IsZero() {
			condition.LastTransitionTime = old.LastTransitionTime
		}
	}
	desired := api.Status{ObservedGeneration: obj.Generation, Conditions: []metav1.Condition{condition}, Proposal: f.Proposal}
	desired.Zone = current.Zone
	desired.ZoneID = current.ZoneID
	desired.OwnerID = current.OwnerID
	if condition.Status == metav1.ConditionTrue && zone != nil {
		if f.Proposal != nil {
			desired.Zone = zone
		} else {
			desired.ZoneID = zone.ZoneID
			desired.OwnerID = ownerID
		}
		expiry := metav1.NewTime(until.Local().Truncate(time.Second))
		desired.VerifiedUntil = &expiry
		if current.VerifiedUntil != nil && current.VerifiedUntil.After(now.Add(15*time.Second)) && current.VerifiedUntil.Before(&expiry) {
			desired.VerifiedUntil = current.VerifiedUntil
		}
	}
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

func (i *inventory) readiness(uid string, now time.Time) (plan.Finding, *api.ZoneReference, time.Time) {
	var empty time.Time
	b := i.Bindings[uid]
	switch {
	case i.problems[uid] == errConflict:
		return plan.Finding{Reason: "OwnershipConflict", Message: "Verify provider ownership markers and the complete recovery inventory."}, nil, empty
	case i.problems[uid] == errKey:
		return plan.Finding{Reason: "KeyUnavailable", Message: "Check delivery of the approved DNS credential."}, nil, empty
	case i.problems[uid] == errPublish:
		return plan.Finding{Reason: "PublicationFailed", Message: "Check provider access and record support. Waiting for fresh verification."}, nil, empty
	case i.problems[uid] != nil || !now.Before(b.ValidUntil.Truncate(time.Second)):
		return plan.Finding{Reason: "EvidenceUnavailable", Message: "Waiting for a complete, current source and provider inventory."}, nil, empty
	case !plan.UniqueBinding(uid, i.p, i.Bindings, now):
		return plan.Finding{Reason: "ClaimConflict", Message: "Resolve competing zone identities before publication."}, nil, empty
	}
	for _, z := range i.zones {
		if string(z.UID) == uid {
			return plan.Finding{Reason: "ZoneVerified", Message: "Verified the hosted zone and credential binding."}, &api.ZoneReference{Name: z.Name, UID: uid, Generation: z.Generation, ZoneID: b.Zone.ZoneID}, b.ValidUntil
		}
	}
	return plan.Incomplete, nil, empty
}

func (i *inventory) report(ctx context.Context, c dynamic.Interface, now time.Time, incomplete bool) error {
	var statusErr error
	for _, z := range i.zones {
		f := i.p.Zones[z.Name]
		var ref *api.ZoneReference
		var until time.Time
		if incomplete {
			f = plan.Incomplete
		} else if f.Reason == "PublicationPending" {
			f, ref, until = i.readiness(string(z.UID), now)
		}
		if err := report(ctx, resource(c, "dnszones"), z.ObjectMeta, z.Status, f, ref, i.Bindings[string(z.UID)].Zone.OwnerID(), until, now); err != nil {
			statusErr = err
		}
	}
	for _, r := range i.records {
		f := i.p.Records[r.Name]
		var ref *api.ZoneReference
		var until time.Time
		if incomplete {
			f = plan.Incomplete
		} else if f.Reason == "PublicationPending" && f.Proposal != nil {
			issue, zone, expiry := i.readiness(f.Proposal.ZoneUID, now)
			switch {
			case plan.ZoneChanged(r, i.p, i.Snapshot):
				f.Reason, f.Message = "ZoneChanged", "Select spec.zone explicitly to move the published record."
			case zone == nil:
				f.Reason, f.Message = issue.Reason, issue.Message
			case i.MissingSources:
				f.Reason, f.Message = "EvidenceUnavailable", "Waiting for the complete source inventory to verify prior destinations."
			case plan.Verified(r, i.p, i.Snapshot, now):
				f.Reason, f.Message = "Published", "Verified the complete owned record set at the provider."
				ref, until = zone, expiry
			}
		}
		if err := report(ctx, resource(c, "dnsrecords"), r.ObjectMeta, r.Status, f, ref, "", until, now); err != nil {
			statusErr = err
		}
	}
	return statusErr
}
