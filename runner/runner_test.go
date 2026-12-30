package runner

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/theking90000/chomage/base"
)

type pass func(context.Context) (base.Result, error)

func (p pass) Reconcile(ctx context.Context) (base.Result, error) { return p(ctx) }

func TestRunContinuously(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		start := time.Now()
		var calls []time.Duration
		root := pass(func(run context.Context) (base.Result, error) {
			calls = append(calls, time.Since(start))
			switch len(calls) {
			case 1:
				return base.Result{State: base.Pending}, nil
			case 2:
				<-run.Done()
				return base.Result{}, run.Err()
			default:
				return base.Result{State: base.Converged}, nil
			}
		})
		err := RunContinuously(ctx, root, 10*time.Second, 2*time.Second)
		want := []time.Duration{0, 0, 12 * time.Second}
		if err != context.DeadlineExceeded || !slices.Equal(calls, want) || time.Since(start) != 15*time.Second {
			t.Fatalf("calls at %v, stopped at %v with %v", calls, time.Since(start), err)
		}
	})
}

func TestRun(t *testing.T) {
	type callerKey struct{}
	ctx := context.WithValue(t.Context(), callerKey{}, "test")
	for _, state := range []base.State{base.Converged, base.Blocked, base.Unknown} {
		want := base.Result{State: state, Message: "final observation"}
		calls := 0
		got, err := Run(ctx, pass(func(ctx context.Context) (base.Result, error) {
			if ctx.Value(callerKey{}) != "test" {
				t.Fatal("lost caller context")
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

func TestRunUntilSettled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		states := []base.State{base.Pending, base.Unknown, base.Pending, base.Converged}
		result, err := RunUntilSettled(t.Context(), pass(func(context.Context) (base.Result, error) {
			state := states[0]
			states = states[1:]
			return base.Result{State: state}, nil
		}), 5*time.Second)
		if err != nil || result.State != base.Converged || time.Since(start) != 5*time.Second {
			t.Fatalf("%v %v %v", result, err, time.Since(start))
		}
	})
}

func TestWakeupOnlyShortensUnknown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		changes := make(chan struct{}, 1)
		start := time.Now()
		var calls []time.Duration
		root := pass(func(ctx context.Context) (base.Result, error) {
			calls = append(calls, time.Since(start))
			switch len(calls) {
			case 1:
				go func() {
					time.Sleep(time.Second)
					changes <- struct{}{}
				}()
			case 2:
				return base.Result{State: base.Pending}, nil
			case 4:
				changes <- struct{}{}
				return base.Result{State: base.Blocked, Message: "approval"}, nil
			}
			return base.Result{State: base.Unknown}, nil
		})
		result, err := RunUntilSettledWithWakeup(t.Context(), root, 5*time.Second, changes)
		want := []time.Duration{0, time.Second, time.Second, 6 * time.Second}
		if err != nil || result.State != base.Blocked || result.Message != "approval" || !slices.Equal(calls, want) {
			t.Fatalf("calls at %v, result %+v, error %v", calls, result, err)
		}
	})
}
