// Package runner drives reconciliation rounds for a single root.
package runner

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/theking90000/chomage/base"
)

// Run repeats the whole root while it reports Pending.
// The caller bounds execution through cancellation or a deadline on ctx.
func Run(ctx context.Context, root base.Reconciler) (base.Result, error) {
	if err := ctx.Err(); err != nil {
		return base.Result{}, err
	}
	for {
		slog.DebugContext(ctx, "Reconciliation round started")
		start := time.Now()
		result, err := root.Reconcile(ctx)
		slog.DebugContext(ctx, "Reconciliation round finished", "duration", time.Since(start),
			"pending", result.State == base.Pending, "failed", err != nil)
		if err != nil {
			return result, err
		}
		if err := ctx.Err(); err != nil || result.State != base.Pending {
			return result, err
		}
	}
}

// RunContinuously starts immediately and waits interval after each Run,
// including failures. Each Run shares one timeout across all its rounds.
func RunContinuously(ctx context.Context, root base.Reconciler, interval, timeout time.Duration) error {
	return RunWithWakeup(ctx, root, interval, timeout, nil)
}

// RunWithWakeup behaves like RunContinuously, but a signal ends the wait early.
// The caller keeps wakeup open and can buffer one signal during a run.
func RunWithWakeup(ctx context.Context, root base.Reconciler, interval, timeout time.Duration, wakeup <-chan struct{}) error {
	if interval <= 0 || timeout <= 0 {
		return errors.New("runner interval and timeout must be positive")
	}
	for {
		run, cancel := context.WithTimeout(ctx, timeout)
		result, err := Run(run, root)
		cancel()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		switch {
		case err != nil:
			slog.ErrorContext(ctx, "Reconciliation failed", "error", err, "message", result.Message)
		case result.State == base.Blocked:
			slog.WarnContext(ctx, "Reconciliation blocked", "message", result.Message)
		case result.State == base.Unknown:
			slog.WarnContext(ctx, "Reconciliation state unknown", "message", result.Message)
		default:
			slog.DebugContext(ctx, "Reconciliation converged", "message", result.Message)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-wakeup:
		case <-time.After(interval):
		}
	}
}

// RunUntilSettled retries Unknown observations after a delay. The
// caller supplies the overall deadline. A Blocked result returns to the caller
// as soon as the immediate rounds have settled.
func RunUntilSettled(ctx context.Context, root base.Reconciler, delay time.Duration) (base.Result, error) {
	return RunUntilSettledWithWakeup(ctx, root, delay, nil)
}

// RunUntilSettledWithWakeup lets a change interrupt only the Unknown retry
// delay. The caller keeps wakeup open until the run returns.
func RunUntilSettledWithWakeup(ctx context.Context, root base.Reconciler, delay time.Duration, wakeup <-chan struct{}) (base.Result, error) {
	if delay <= 0 {
		return base.Result{}, errors.New("retry delay must be positive")
	}
	for {
		r, err := Run(ctx, root)
		if err != nil || r.State != base.Unknown {
			return r, err
		}
		slog.DebugContext(ctx, "Waiting for reconciliation", "delay", delay, "message", r.Message)
		select {
		case <-ctx.Done():
			return r, ctx.Err()
		case <-wakeup:
		case <-time.After(delay):
		}
	}
}
