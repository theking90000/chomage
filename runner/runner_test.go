package runner

import (
	"context"
	"errors"
	"testing"

	"github.com/theking90000/chomage/base"
)

type pass func(context.Context) (base.Result, error)

func (p pass) Reconcile(ctx context.Context) (base.Result, error) { return p(ctx) }

func TestRun(t *testing.T) {
	ctx := base.WithEnvironment(t.Context(), "test")
	for _, state := range []base.State{base.Converged, base.Blocked, base.Unknown} {
		want := base.Result{State: state, Message: "final observation"}
		calls := 0
		got, err := Run(ctx, pass(func(ctx context.Context) (base.Result, error) {
			if env, ok := base.EnvironmentFrom[string](ctx); !ok || env != "test" {
				t.Fatal("lost caller environment")
			}
			calls++
			if calls < 3 {
				return base.Result{State: base.Pending}, nil
			}
			return want, nil
		}))
		if err != nil || calls != 3 || got != want {
			t.Fatalf("want %+v after 3 rounds, got %+v after %d: %v", want, got, calls, err)
		}
	}
}

func TestFailureStopsPending(t *testing.T) {
	failure := errors.New("failed pass")
	want := base.Result{State: base.Pending, Message: "another child changed"}
	calls := 0
	got, err := Run(t.Context(), pass(func(context.Context) (base.Result, error) {
		calls++
		return want, failure
	}))
	if calls != 1 || got != want || err != failure {
		t.Fatalf("got %+v after %d calls: %v", got, calls, err)
	}
}

func TestCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	root := pass(func(context.Context) (base.Result, error) {
		calls++
		cancel()
		return base.Result{State: base.Converged}, nil
	})
	for range 2 {
		if _, err := Run(ctx, root); err != context.Canceled || calls != 1 {
			t.Fatalf("got %v after %d calls", err, calls)
		}
	}
}

func TestPendingUntilCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	const cancelAt = 1025 // Beyond the former round limit.
	calls := 0
	got, err := Run(ctx, pass(func(context.Context) (base.Result, error) {
		calls++
		if calls == cancelAt {
			cancel()
		} else if calls > cancelAt {
			t.Fatal("started another round after cancellation")
		}
		return base.Result{State: base.Pending}, nil
	}))
	if err != context.Canceled || calls != cancelAt || got.State != base.Pending {
		t.Fatalf("got %+v after %d calls: %v", got, calls, err)
	}
}
