package delivery

import (
	"context"
	"reflect"
	"slices"
	"strings"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/flux/source"
)

// Revoke bindings before changing roles or granting a new identity.
type permissionPlan struct {
	remove, apply []action
	pending       []string
}

// Tie each grant change to its declaration, including revocations after
// the declaration has disappeared.
func grantDescription(a action, change string) string {
	if userGrantObject(a.object) {
		return "KubernetesAccess/" + strings.TrimPrefix(a.object.Metadata.Name, accessPrefix) + " · " + change
	}
	if apiControllerObject(a.object) && strings.HasPrefix(a.object.Metadata.Name, apiControllerPrefix) {
		return "Application/" + strings.TrimPrefix(a.object.Metadata.Name, apiControllerPrefix) + " · " + change
	}
	if permissionObject(a.object) {
		return "Permission/" + strings.TrimPrefix(a.object.Metadata.Name, source.PermissionPrefix) + " · " + change
	}
	return change
}

func (k client) accessChanges(ctx context.Context) (permissionPlan, error) {
	var p permissionPlan
	if err := k.planPermissions(ctx, &p); err != nil {
		return p, err
	}
	slices.Reverse(p.remove)
	retired, err := k.retiredRegistries(ctx)
	p.remove = append(p.remove, retired...)
	return p, err
}

func (k client) reconcileAccess(ctx context.Context, planOnly bool, out *Result) error {
	p, err := k.accessChanges(ctx)
	if err != nil {
		return err
	}
	for _, a := range p.remove {
		out.Proposed = append(out.Proposed, grantDescription(a, "remove "+key(a.object)))
	}
	for _, a := range p.apply {
		out.Proposed = append(out.Proposed, grantDescription(a, a.description()))
	}
	if planOnly || len(p.remove)+len(p.apply) == 0 {
		out.Pending = strings.Join(p.pending, ". ")
		return nil
	}
	if err := k.checkSource(ctx); err != nil {
		return err
	}
	// A provider can change while the grant inventory is being read.
	if k.extensions != nil {
		current, err := intent.Discover(ctx, k.readExtension)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(k.extensions.ApplicationDefinitions(), current.ApplicationDefinitions()) {
			return errConcurrent
		}
	}
	for _, a := range p.remove {
		if err := k.withdraw(ctx, a); err != nil {
			return err
		}
		out.Applied = append(out.Applied, grantDescription(a, "removed "+key(a.object)))
	}
	if err := k.checkDispatch(ctx); err != nil {
		return err
	}
	for _, a := range p.apply {
		if err := k.applyOnce(ctx, a); err != nil {
			return err
		}
		out.Applied = append(out.Applied, grantDescription(a, "verified "+a.description()))
	}
	again, err := k.accessChanges(ctx)
	if err != nil {
		return err
	}
	if len(again.remove)+len(again.apply) != 0 {
		return errConcurrent
	}
	out.Pending = strings.Join(again.pending, ". ")
	return nil
}
