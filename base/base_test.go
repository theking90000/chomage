package base_test

import (
	"context"
	"errors"
	"testing"

	"github.com/theking90000/chomage/base"
)

// A write may take effect even if the pass is canceled before verification.
type target struct {
	value, writes int
	unreadable    bool
}

type fake struct {
	target     *target
	desired    int
	afterWrite func()
}

func (f fake) Reconcile(ctx context.Context) (base.Result, error) {
	if err := ctx.Err(); err != nil {
		return base.Result{}, err
	}
	if f.target.unreadable {
		return base.Result{State: base.Unknown, Message: "cannot read value"}, nil
	}
	if f.target.value != f.desired {
		f.target.value = f.desired
		f.target.writes++
		f.afterWrite()
		if err := ctx.Err(); err != nil {
			return base.Result{}, err
		}
	}
	if f.target.value != f.desired {
		return base.Result{State: base.Pending, Message: "value changed during verification"}, nil
	}
	return base.Result{State: base.Converged}, nil
}

func TestInvalidationDuringPass(t *testing.T) {
	invalidate, signal := base.NewInvalidationSignal()
	current := &target{}
	var r base.Reconciler = fake{target: current, desired: 1, afterWrite: func() {
		current.value = 2
		invalidate()
		invalidate()
	}}

	invalidate()
	select {
	case <-signal:
	default:
		t.Fatal("missing initial invalidation")
	}
	result, err := r.Reconcile(context.Background())
	if err != nil || result.State != base.Pending {
		t.Fatalf("unexpected result after drift: %v, %v", result, err)
	}
	select {
	case <-signal:
		r = fake{target: current, desired: 1, afterWrite: func() {}}
		result, err = r.Reconcile(context.Background())
		if err != nil || result.State != base.Converged || current.value != 1 {
			t.Fatalf("failed to repair drift: %v, %v, value=%d", result, err, current.value)
		}
	default:
		t.Fatal("lost invalidation during reconciliation")
	}
	select {
	case <-signal:
		t.Fatal("duplicate notifications were not coalesced")
	default:
	}
}

func TestFreshPassAfterCancellation(t *testing.T) {
	current := &target{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := fake{target: current, desired: 1, afterWrite: cancel}
	if _, err := first.Reconcile(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation after write, got %v", err)
	}

	current.unreadable = true
	next := fake{target: current, desired: 1, afterWrite: func() { t.Fatal("repeated write") }}
	result, err := next.Reconcile(context.Background())
	if err != nil || result.State != base.Unknown {
		t.Fatalf("unexpected result without evidence: %v, %v", result, err)
	}

	current.unreadable = false
	result, err = next.Reconcile(context.Background())
	if err != nil || result.State != base.Converged || current.writes != 1 {
		t.Fatalf("expected verified recovery after one write, got %v, %v, writes=%d", result, err, current.writes)
	}
}
