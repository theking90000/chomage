package compose

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/theking90000/chomage/base"
)

func TestMerge(t *testing.T) {
	if got := Merge(); got.State != base.Converged {
		t.Fatalf("empty group: %+v", got)
	}
	states := []base.State{base.Converged, base.Unknown, base.Blocked, base.Pending}
	for i, higher := range states {
		for _, lower := range states[:i+1] {
			a, b := base.Result{State: higher}, base.Result{State: lower}
			if Merge(a, b).State != higher || Merge(b, a).State != higher {
				t.Fatalf("expected %v to take precedence over %v", higher, lower)
			}
		}
	}
}

type pass func(context.Context) (base.Result, error)

func (f pass) Reconcile(ctx context.Context) (base.Result, error) { return f(ctx) }

func TestSequential(t *testing.T) {
	var state base.State
	var failure error
	calls := 0
	chain := Sequential{
		pass(func(context.Context) (base.Result, error) { return base.Result{State: state}, failure }),
		pass(func(context.Context) (base.Result, error) {
			calls++
			return base.Result{State: base.Converged}, nil
		}),
	}
	for _, state = range []base.State{base.Pending, base.Converged, base.Blocked, base.Unknown} {
		if got, err := chain.Reconcile(t.Context()); err != nil || got.State != state {
			t.Fatalf("prerequisite %v: got %+v, %v", state, got, err)
		}
	}
	state, failure = base.Converged, errors.New("failed")
	if _, err := chain.Reconcile(t.Context()); !errors.Is(err, failure) || calls != 1 {
		t.Fatalf("expected one dependent pass and prerequisite error, got %d calls and %v", calls, err)
	}
}

func TestGroup(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	failure := errors.New("failed")
	var calls int
	group := Group{
		pass(func(context.Context) (base.Result, error) { return base.Result{}, failure }),
		Group{pass(func(context.Context) (base.Result, error) {
			calls++
			return base.Result{State: base.Pending}, nil
		})},
	}
	if _, err := group.Reconcile(ctx); !errors.Is(err, failure) || calls != 1 {
		t.Fatalf("expected an independent pass after failure, got %d calls and %v", calls, err)
	}
	cancel()
	if _, err := group.Reconcile(ctx); !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("expected cancellation, got %d calls and %v", calls, err)
	}
}

func TestParallel(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	first, second := errors.New("first"), errors.New("second")
	release := make(chan struct{})
	group := Parallel{
		pass(func(ctx context.Context) (base.Result, error) {
			select {
			case <-release:
			case <-ctx.Done():
				return base.Result{}, ctx.Err()
			}
			return base.Result{State: base.Blocked, Message: "blocked"}, nil
		}),
		pass(func(context.Context) (base.Result, error) {
			return base.Result{Message: "discard"}, first
		}),
		pass(func(context.Context) (base.Result, error) {
			defer close(release)
			return base.Result{State: base.Pending, Message: "pending"}, nil
		}),
		pass(func(context.Context) (base.Result, error) {
			return base.Result{}, second
		}),
	}
	got, err := group.Reconcile(ctx)
	if got.State != base.Pending || got.Message != "blocked\npending" ||
		!errors.Is(err, first) || !errors.Is(err, second) || err.Error() != "first\nsecond" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestParallelCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var finished int
		group := Parallel{
			pass(func(ctx context.Context) (base.Result, error) {
				cancel()
				<-ctx.Done()
				time.Sleep(time.Second) // Simulate cleanup after cancellation.
				finished++
				return base.Result{State: base.Pending}, nil
			}),
		}
		// The first pass must join the child and the canceled retry must skip it.
		for range 2 {
			got, err := group.Reconcile(ctx)
			if got != (base.Result{}) || err != context.Canceled || finished != 1 {
				t.Fatalf("got %+v, %v, %d children finished", got, err, finished)
			}
		}
	})
}
