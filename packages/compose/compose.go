// Package compose combines reconcilers into a single reconciliation pass.
package compose

import (
	"context"
	"errors"
	"strings"

	"github.com/theking90000/chomage/base"
)

// Group gives each child one pass in the same environment.
type Group []base.Reconciler

func (g Group) Reconcile(ctx context.Context) (base.Result, error) {
	var results []base.Result
	var errs []error
	for _, child := range g {
		if ctx.Err() != nil {
			break
		}
		result, err := child.Reconcile(ctx)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		results = append(results, result)
	}
	if err := ctx.Err(); err != nil {
		return base.Result{}, err
	}
	return Merge(results...), errors.Join(errs...)
}

// Merge retains child messages in order. An empty group has converged.
func Merge(results ...base.Result) base.Result {
	priority := map[base.State]int{
		base.Converged: 0, base.Unknown: 1, base.Blocked: 2, base.Pending: 3,
	}
	state := base.Converged
	var messages []string
	for _, result := range results {
		if priority[result.State] > priority[state] {
			state = result.State
		}
		if result.Message != "" {
			messages = append(messages, result.Message)
		}
	}
	return base.Result{State: state, Message: strings.Join(messages, "\n")}
}
