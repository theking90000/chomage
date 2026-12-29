package main

import (
	"context"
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

func TestDNSWatchAndPolling(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		client := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
			domains: "DomainList", bindings: "DNSBindingList",
		}, testSecret())
		streams := map[schema.GroupVersionResource]*watch.RaceFreeFakeWatcher{
			domains: watch.NewRaceFreeFake(), bindings: watch.NewRaceFreeFake(), edges: watch.NewRaceFreeFake(),
		}
		client.PrependWatchReactor("*", func(a ktesting.Action) (bool, watch.Interface, error) {
			return true, streams[a.GetResource()], nil
		})
		go dnsController.Run(ctx, reconciler{client: client, namespace: "system", secret: "dns-providers"}, client)
		check := func(want int) {
			t.Helper()
			synctest.Wait()
			runs := 0
			for _, a := range client.Actions() {
				if a.Matches("list", "domains") {
					runs++
				}
			}
			client.ClearActions()
			if runs != want {
				t.Fatalf("got %d domain lists, want %d", runs, want)
			}
		}
		check(1)
		for _, resource := range []schema.GroupVersionResource{domains, bindings, edges} {
			obj := &unstructured.Unstructured{}
			obj.SetUID("test")
			obj.SetGeneration(1)
			streams[resource].Add(obj)
			check(1)
			obj.Object["status"] = map[string]any{}
			streams[resource].Modify(obj)
			if resource == edges {
				check(1)
			} else {
				check(0)
				obj.SetGeneration(2)
				streams[resource].Modify(obj)
				check(1)
			}
		}
		time.Sleep(30 * time.Second)
		check(1)
	})
}
