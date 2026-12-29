package main

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/theking90000/chomage/base"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/dynamic/fake"
	ktesting "k8s.io/client-go/testing"
)

type observationCounter struct{ calls atomic.Int32 }

func (n *observationCounter) Reconcile(context.Context) (base.Result, error) {
	n.calls.Add(1)
	return base.Result{State: base.Converged}, nil
}

func TestEdgeWatchAndHostPolling(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		client := fake.NewSimpleDynamicClient(runtime.NewScheme())
		stream := watch.NewRaceFreeFake()
		client.PrependWatchReactor("*", func(action ktesting.Action) (bool, watch.Interface, error) {
			if action.GetResource() != edges || action.GetNamespace() != "" {
				t.Errorf("unexpected Edge watch: %+v", action)
			}
			return true, stream, nil
		})
		var runs observationCounter
		go edgeController.Run(ctx, &runs, client)
		check := func(want int32) {
			t.Helper()
			synctest.Wait()
			if got := runs.calls.Load(); got != want {
				t.Fatalf("got %d runs, want %d", got, want)
			}
		}
		check(1)
		obj := &unstructured.Unstructured{}
		obj.SetUID("edge-a")
		obj.SetGeneration(1)
		stream.Add(obj)
		check(2)
		obj.Object["status"] = map[string]any{"members": []any{}}
		stream.Modify(obj)
		check(2)
		obj.SetGeneration(2)
		stream.Modify(obj)
		check(3)
		time.Sleep(10 * time.Second)
		check(4)
		stream.Delete(obj)
		check(5)
	})
}
