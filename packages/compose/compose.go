// Package compose combines reconcilers into a single reconciliation pass.
package compose

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/theking90000/chomage/base"
)

// Group runs children one at a time in the same environment.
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

// Parallel runs independent children concurrently and joins them before
// returning. Use it for bounded groups whose children and shared environment
// support concurrent use. Results and errors follow declaration order.
type Parallel []base.Reconciler

func (p Parallel) Reconcile(ctx context.Context) (base.Result, error) {
	results := make([]base.Result, len(p))
	errs := make([]error, len(p))
	var workers sync.WaitGroup
	for i, child := range p {
		if ctx.Err() != nil {
			break
		}
		workers.Go(func() {
			if ctx.Err() != nil {
				return
			}
			results[i], errs[i] = child.Reconcile(ctx)
		})
	}
	workers.Wait()
	if err := ctx.Err(); err != nil {
		return base.Result{}, err
	}
	// As in Group, a failed pass contributes only its error.
	successful := results[:0]
	for i, result := range results {
		if errs[i] == nil {
			successful = append(successful, result)
		}
	}
	return Merge(successful...), errors.Join(errs...)
}

// Sequential rechecks prerequisites from the start on every pass.
// Each child runs only after all preceding children have converged.
type Sequential []base.Reconciler

func (s Sequential) Reconcile(ctx context.Context) (base.Result, error) {
	var results []base.Result
	for _, child := range s {
		if err := ctx.Err(); err != nil {
			return base.Result{}, err
		}
		result, err := child.Reconcile(ctx)
		if err != nil {
			return base.Result{}, err
		}
		results = append(results, result)
		if result.State != base.Converged {
			break
		}
	}
	return Merge(results...), ctx.Err()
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
