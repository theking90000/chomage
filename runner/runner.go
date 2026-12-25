// Package runner drives reconciliation rounds for a single root.
package runner

import (
	"context"
	"errors"

	"github.com/theking90000/chomage/base"
)

const maxRounds = 1024

// Run repeats the whole root while it reports Pending. It returns the last
// result and an error on failure, cancellation or exhaustion of the round limit.
func Run(ctx context.Context, root base.Reconciler) (base.Result, error) {
	if err := ctx.Err(); err != nil {
		return base.Result{}, err
	}
	var result base.Result
	for range maxRounds {
		var err error
		result, err = root.Reconcile(ctx)
		if err != nil {
			return result, err
		}
		if err := ctx.Err(); err != nil || result.State != base.Pending {
			return result, err
		}
	}
	return result, errors.New("runner: reconciliation round limit reached")
}
