package delivery

import (
	"context"
	"slices"
)

// Revoke bindings before changing roles or granting a new identity.
type permissionPlan struct {
	remove, apply []action
	pending       string
}

func (k client) permissionChanges(ctx context.Context) (permissionPlan, error) {
	var p permissionPlan
	err := k.planPermissions(ctx, &p)
	slices.Reverse(p.remove)
	return p, err
}

func (k client) reconcilePermissions(ctx context.Context, planOnly bool, out *Result) error {
	p, err := k.permissionChanges(ctx)
	if err != nil {
		return err
	}
	for _, a := range p.remove {
		out.Proposed = append(out.Proposed, "remove "+key(a.object))
	}
	for _, a := range p.apply {
		out.Proposed = append(out.Proposed, a.description())
	}
	if planOnly || len(p.remove)+len(p.apply) == 0 {
		out.Pending = p.pending
		return nil
	}
	if err := k.checkSource(ctx); err != nil {
		return err
	}
	for _, a := range p.remove {
		if err := k.withdraw(ctx, a); err != nil {
			return err
		}
		out.Applied = append(out.Applied, "removed "+key(a.object))
	}
	if err := k.checkDispatch(ctx); err != nil {
		return err
	}
	for _, a := range p.apply {
		if err := k.applyOnce(ctx, a); err != nil {
			return err
		}
		out.Applied = append(out.Applied, "verified "+a.description())
	}
	again, err := k.permissionChanges(ctx)
	if err != nil {
		return err
	}
	if len(again.remove)+len(again.apply) != 0 {
		return errConcurrent
	}
	out.Pending = again.pending
	return nil
}
