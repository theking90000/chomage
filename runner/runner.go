// Package runner drives reconciliation rounds for a single root.
package runner

import (
	"context"

	"github.com/theking90000/chomage/base"
)

// Run repeats the whole root while it reports Pending.
// The caller bounds execution through cancellation or a deadline on ctx.
func Run(ctx context.Context, root base.Reconciler) (base.Result, error) {
	if err := ctx.Err(); err != nil {
		return base.Result{}, err
	}
	for {
		result, err := root.Reconcile(ctx)
		if err != nil {
			return result, err
		}
		if err := ctx.Err(); err != nil || result.State != base.Pending {
			return result, err
		}
	}
}
