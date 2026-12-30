package main

import (
	"context"
	"log/slog"
	"slices"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/chart"
	"github.com/theking90000/chomage/packages/controller"
	"github.com/theking90000/chomage/packages/flux"
	"github.com/theking90000/chomage/packages/kubernetes"
	"github.com/theking90000/chomage/packages/resources/server"
	"github.com/theking90000/chomage/packages/secrets"
)

// Release access before rechecking Git and identity, even when either
// prerequisite prevents the target from running on this pass.
type bootstrap struct {
	server.Reconciler
	target *watchedTarget
}

func (b *bootstrap) Reconcile(ctx context.Context) (base.Result, error) {
	b.target.stop()
	return b.Reconciler.Reconcile(ctx)
}

// The managed API is available only inside the identity child. Borrow that
// access for one Unknown wait, then recheck the route and identity next pass.
type watchedTarget struct {
	child   base.Reconciler
	changes chan struct{}
	cancel  context.CancelFunc
	done    chan struct{}
}

func (t *watchedTarget) Reconcile(ctx context.Context) (base.Result, error) {
	result, err := t.child.Reconcile(ctx)
	if err == nil && result.State == base.Unknown {
		// Client setup also consumes the retry budget. A missing target or
		// failed watch must never delay the next ordinary observation.
		wait, cancel := context.WithCancel(ctx)
		t.cancel = cancel
		t.done = make(chan struct{})
		go t.listen(wait)
	}
	return result, err
}

func (t *watchedTarget) listen(ctx context.Context) {
	defer close(t.done)
	client, err := kubernetes.ClientFromContext(ctx)
	if err != nil {
		slog.DebugContext(ctx, "Managed API unavailable for watches")
		return
	}
	defer client.Close()
	config := controller.Config{
		WakeOnReconnect: true,
		Watches:         slices.Concat(chart.Watches(), flux.Watches(), secrets.Watches()),
	}
	stop := config.Listen(ctx, client, t.changes)
	defer stop()
	<-ctx.Done()
}

func (t *watchedTarget) stop() {
	if t.cancel != nil {
		t.cancel()
		<-t.done
		t.cancel = nil
		// A timer and a change may have fired together.
		select {
		case <-t.changes:
		default:
		}
	}
}
