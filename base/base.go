// Package base defines a single reconciliation pass and its outcome.
package base

import "context"

// A Reconciler chooses the scope of one pass and obtains its own intent
// and observations. The host controls authority to observe, act and delegate
// independently.
//
// Reconcile validates intent and compares it with fresh observations.
// Missing evidence cannot establish absence or justify a change. Before
// applying a difference, recheck identity, ownership, authority and the
// conditions that justified it. Verify the effect by observing again.
// If observations already match intent, make no writes.
//
// Return an error if execution fails or is canceled. In that case the host
// cannot rely on the result. A new pass must observe before retrying, even
// when the previous pass failed after a write.
type Reconciler interface {
	Reconcile(context.Context) (Result, error)
}

// Result describes the outcome of a completed pass.
type Result struct {
	State   State
	Message string // What was verified or what prevents verification.
}

// State summarizes convergence across the scope of a pass.
type State uint8

const (
	// Unknown means evidence is insufficient to determine the outcome.
	Unknown State = iota
	// Pending means more work or time is needed to reach convergence.
	Pending
	// Blocked means a known obstacle prevents progress.
	Blocked
	// Converged means fresh observations verified all desired effects.
	Converged
)

// NewInvalidationSignal returns a nonblocking callback and its coalescing
// signal. A signal suggests another observation and grants no authority.
// Receive before starting a pass so a notification arriving during the
// pass remains available for the next one.
func NewInvalidationSignal() (invalidate func(), signal <-chan struct{}) {
	ch := make(chan struct{}, 1)
	return func() {
		select {
		case ch <- struct{}{}:
		default:
		}
	}, ch
}
