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

type environmentKey struct{}

// WithEnvironment derives a context with one explicit environment for this
// pass. It replaces any inherited environment. Pass nil to clear it.
func WithEnvironment(ctx context.Context, env any) context.Context {
	return context.WithValue(ctx, environmentKey{}, env)
}

// EnvironmentFrom reports whether the pass has an environment of type E.
func EnvironmentFrom[E any](ctx context.Context) (E, bool) {
	env, ok := ctx.Value(environmentKey{}).(E)
	return env, ok
}

// Result describes the outcome of a completed pass.
type Result struct {
	State   State
	Message string // What was verified or what prevents verification.
}

// State summarizes one pass. Only Pending requests another immediate round.
type State uint8

const (
	// Unknown means evidence is insufficient to determine the outcome.
	Unknown State = iota
	// Pending requests another immediate round for all reconcilers.
	// Return it when this pass changed a condition that could affect
	// another pass, even if its own work is complete. Also return it
	// when more work can proceed now, even if some work is blocked.
	// Waiting for a timer, an external event or approval alone never
	// warrants another immediate round.
	Pending
	// Blocked means a known obstacle prevents progress.
	Blocked
	// Converged means fresh observations verified all desired effects.
	Converged
)
