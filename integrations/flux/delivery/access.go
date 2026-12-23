package delivery

import (
	"context"
	"errors"
	"slices"
	"strings"

	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/flux/source"
)

// Revoke bindings before changing roles or granting a new identity.
type permissionPlan struct {
	runtimeChanges []string
	grants         []runtimeGrant
	remove, apply  []action
	pending        []string
}

// Tie each grant change to its declaration, including revocations after
// the declaration has disappeared.
func grantDescription(a action, change string) string {
	if userGrantObject(a.object) {
		return "KubernetesAccess/" + strings.TrimPrefix(a.object.Metadata.Name, accessPrefix) + " · " + change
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
	if err := k.reconcileGrants(ctx, planOnly, out); err != nil {
		return err
	}
	return k.reconcileCredentials(ctx, planOnly, out)
}

func (k client) reconcileGrants(ctx context.Context, planOnly bool, out *Result) error {
	p, err := k.accessChanges(ctx)
	if err != nil {
		return err
	}
	out.Proposed = append(out.Proposed, p.runtimeChanges...)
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
	if len(p.grants) > 0 {
		if k.approve == nil {
			return errors.New("interactive approval required for extra Application access")
		}
		if err := k.approve(ctx, strings.Join(p.runtimeChanges, "\n")+"\nApprove these runtime grants?"); err != nil {
			return err
		}
	}
	if err := k.checkSource(ctx); err != nil {
		return err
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
		if name, ok := strings.CutPrefix(a.object.Metadata.Name, flux.RuntimeGrantPrefix); ok {
			i := slices.IndexFunc(p.grants, func(g runtimeGrant) bool { return g.name == name })
			if i < 0 {
				return errRole
			}
			if err := k.checkRuntimeGrant(ctx, p.grants[i], a.object.Kind == "RoleBinding"); err != nil {
				return err
			}
		}
		if err := k.applyOnce(ctx, a); err != nil {
			return err
		}
		out.Applied = append(out.Applied, grantDescription(a, "verified "+a.description()))
	}
	// A withdrawal may immediately make a new subject eligible. Its grant
	// requires a separate plan and approval. Each write above was verified.
	if len(p.pending) != 0 && len(p.remove) != 0 {
		out.Pending = strings.Join(p.pending, ". ")
		return nil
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
