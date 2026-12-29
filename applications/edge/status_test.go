package main

import (
	"context"
	"net/netip"
	"os"
	"testing"
	"time"

	"github.com/theking90000/chomage/applications/edge/topology"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/clientcmd"
)

// A fake dynamic client does not implement the CRD's field ownership rules.
func TestStatusOwnership(t *testing.T) {
	path := os.Getenv("EDGE_TEST_KUBECONFIG")
	if path == "" {
		t.Skip("requires a disposable API server with the Edge CRD")
	}
	cfg, err := clientcmd.BuildConfigFromFlags("", path)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Timeout = 10 * time.Second
	client, err := dynamic.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	api := client.Resource(edges)
	ctx := t.Context()
	members := []any{
		map[string]any{"machine": "test-paris", "address": "192.0.2.1"},
		map[string]any{"machine": "test-berlin", "address": "192.0.2.2"},
	}
	e, err := api.Create(ctx, &u.Unstructured{Object: map[string]any{
		"apiVersion": edges.GroupVersion().String(), "kind": "Edge",
		"metadata": map[string]any{"generateName": "edge-test-"},
		"spec":     map[string]any{"members": members},
	}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	name, uid := e.GetName(), e.GetUID()
	t.Cleanup(func() {
		if err := api.Delete(context.Background(), name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid}}); err != nil {
			t.Error(err)
		}
	})
	// Both agents act on the same initial read, even if writes serialize.
	now := time.Now()
	results := make(chan error, 2)
	for _, raw := range members {
		m := raw.(map[string]any)
		a := agent{m["machine"].(string), api}
		local := []topology.Local{{Interface: "uplink0", Address: netip.MustParseAddr(m["address"].(string))}}
		go func() { _, err := a.sync(ctx, e, local, now); results <- err }()
	}
	for range 2 {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	current, err := api.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range members {
		m := raw.(map[string]any)
		o, err := member[topology.Observation](current, "status", m["machine"].(string))
		if err != nil || o.Address != m["address"] {
			t.Fatal(o, err)
		}
	}
	if err := u.SetNestedSlice(current.Object, members[1:], "spec", "members"); err != nil {
		t.Fatal(err)
	}
	current, err = api.Update(ctx, current, metav1.UpdateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (agent{"test-paris", api}).sync(ctx, current, nil, now); err != nil {
		t.Fatal(err)
	}
	current, err = api.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	remaining, _, err := u.NestedSlice(current.Object, "status", "members")
	if err != nil || len(remaining) != 1 || remaining[0].(map[string]any)["machine"] != "test-berlin" {
		t.Fatal(remaining, err)
	}
}
