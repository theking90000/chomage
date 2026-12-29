package controller

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/theking90000/chomage/base"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/dynamic/fake"
	ktesting "k8s.io/client-go/testing"
)

type reconcileFunc func(context.Context) (base.Result, error)

func (f reconcileFunc) Reconcile(ctx context.Context) (base.Result, error) { return f(ctx) }

func TestCoalesceDuringRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		client := fake.NewSimpleDynamicClient(runtime.NewScheme())
		stream := watch.NewRaceFreeFake()
		client.PrependWatchReactor("*", func(ktesting.Action) (bool, watch.Interface, error) {
			return true, stream, nil
		})
		config := Config{Interval: time.Minute, Timeout: time.Minute, Watches: []Watch{{Resource: schema.GroupVersionResource{Version: "v1", Resource: "pods"}}}}
		release := make(chan struct{})
		runs := 0
		root := reconcileFunc(func(ctx context.Context) (base.Result, error) {
			runs++
			if runs == 1 {
				select {
				case <-release:
				case <-ctx.Done():
				}
			}
			return base.Result{State: base.Converged}, nil
		})
		done := make(chan error, 1)
		go func() { done <- config.Run(ctx, root, client) }()
		synctest.Wait()
		for range 10 {
			stream.Modify(&unstructured.Unstructured{})
		}
		synctest.Wait()
		if runs != 1 {
			t.Fatalf("expected one active run, got %d", runs)
		}
		close(release)
		synctest.Wait()
		if runs != 2 {
			t.Fatalf("expected one follow-up, got %d total runs", runs)
		}
		cancel()
		if err := <-done; err != context.Canceled || !stream.IsStopped() {
			t.Fatalf("shutdown returned %v, stopped=%t", err, stream.IsStopped())
		}
	})
}
