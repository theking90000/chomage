package main

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/dynamic/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestWatchWakeups(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		client := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{packages: "PackageList"})
		streams := map[schema.GroupVersionResource]*watch.RaceFreeFakeWatcher{}
		client.PrependWatchReactor("*", func(action ktesting.Action) (bool, watch.Interface, error) {
			resource := action.GetResource()
			namespace, selector := "", ""
			if resource == images || resource == policies {
				namespace, selector = "test", manager+"=demo"
			}
			if action.GetNamespace() != namespace || action.(ktesting.WatchAction).GetWatchRestrictions().Labels.String() != selector {
				t.Errorf("unexpected scope for %s: %+v", resource, action)
			}
			stream := watch.NewRaceFreeFake()
			streams[resource] = stream
			return true, stream, nil
		})
		a := updater{client: client, name: "demo", namespace: "test"}
		changes := a.watchChanges(ctx, client)
		synctest.Wait()
		if len(streams) != 4 {
			t.Fatalf("expected four watches, got %d", len(streams))
		}
		checkRuns := func(want int) {
			t.Helper()
			synctest.Wait()
			got := 0
			for _, action := range client.Actions() {
				if action.Matches("list", "packages") {
					got++
				}
			}
			if got != want {
				t.Fatalf("got %d package lists, want %d", got, want)
			}
		}
		go run(ctx, a, changes)
		checkRuns(1)
		obj := &unstructured.Unstructured{}
		streams[packages].Add(obj)
		checkRuns(2)
		streams[policies].Modify(obj)
		checkRuns(3)
		streams[images].Delete(obj)
		checkRuns(4)
		old := streams[repositories]
		old.Stop()
		synctest.Wait()
		time.Sleep(5 * time.Second)
		synctest.Wait()
		if old == streams[repositories] {
			t.Fatal("repository watch did not reconnect")
		}
		streams[repositories].Modify(obj)
		checkRuns(5)
	})
}

func TestPollingWithoutWatches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		client := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{packages: "PackageList"})
		watches := fake.NewSimpleDynamicClient(runtime.NewScheme())
		watches.PrependWatchReactor("*", func(ktesting.Action) (bool, watch.Interface, error) {
			return true, nil, errors.New("watch unavailable")
		})
		a := updater{client: client}
		go run(ctx, a, a.watchChanges(ctx, watches))
		synctest.Wait()
		time.Sleep(time.Minute)
		synctest.Wait()
		if got := len(client.Actions()); got != 2 {
			t.Fatalf("expected startup and periodic reconciliation, got %d actions", got)
		}
	})
}
