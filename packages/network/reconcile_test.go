package network

import (
	"context"
	"errors"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/packages/resources/server"
)

type consumer func(context.Context)

func (f consumer) Reconcile(ctx context.Context) (base.Result, error) {
	f(ctx)
	return base.Result{State: base.Converged}, nil
}

func TestCurrentFromDeclarations(t *testing.T) {
	var host server.Reconciler
	defer host.Destroy()
	check := consumer(func(ctx context.Context) {
		api, err := resources.ClientFromContext(ctx)
		if err != nil {
			t.Fatal(err)
		}
		create := func(gvr schema.GroupVersionResource, kind, name string, spec map[string]any) *unstructured.Unstructured {
			t.Helper()
			o, err := api.Resource(gvr).Create(ctx, &unstructured.Unstructured{Object: map[string]any{
				"apiVersion": version.String(), "kind": kind, "metadata": map[string]any{"name": name}, "spec": spec,
			}}, metav1.CreateOptions{})
			if err != nil {
				t.Fatal(err)
			}
			return o
		}
		laptop := create(members, "NetworkMember", "laptop", map[string]any{
			"key":     "laptop-wireguard",
			"network": "backbone", "address": "10.68.0.2", "publicKey": "xUcY1EKI+qLoYEw8bfiAYMpNALQjdADWLIhD3nwvHXk=",
		})
		if _, err := Current(ctx, "laptop"); !errors.Is(err, ErrIncomplete) {
			t.Fatalf("missing network: %v", err)
		}

		create(networks, "Network", "backbone", map[string]any{"subnet": "10.68.0.0/24"})
		create(networks, "Network", "other", map[string]any{"subnet": "10.68.0.0/24"})
		beacon := create(members, "NetworkMember", "beacon", map[string]any{
			"key":     "beacon-wireguard",
			"network": "backbone", "address": "10.68.0.1", "publicKey": "Ddd7cN+c15PzssB2EbipOsbyJquv2vORfrYVX+0sgF8=",
			"endpoint": "192.0.2.10:51820",
		})
		// No reconciliation pass between declaration changes and reads.
		a, err := Current(ctx, "laptop")
		if err != nil || a.Key != "laptop-wireguard" || len(a.Topology.Peers) != 1 || a.Topology.Peers[0].Endpoint != "192.0.2.10:51820" {
			t.Fatalf("laptop: %+v, %v", a, err)
		}
		b, err := Current(ctx, "beacon")
		if err != nil || b.Revision == "" || b.Revision != a.Revision {
			t.Fatalf("beacon: %+v, %v", b, err)
		}

		client := api.Resource(members)
		beacon.Object["spec"].(map[string]any)["network"] = "other"
		if _, err := client.Update(ctx, beacon, metav1.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
		after, err := Current(ctx, "laptop")
		if err != nil || after.Revision == a.Revision || len(after.Topology.Peers) != 0 {
			t.Fatalf("after moving the peer: %+v, %v", after, err)
		}
		moved, err := Current(ctx, "beacon")
		if err != nil || moved.Network != "other" || len(moved.Topology.Peers) != 0 {
			t.Fatalf("moved member: %+v, %v", moved, err)
		}
		got, err := client.Get(ctx, "laptop", metav1.GetOptions{})
		if err != nil || got.GetResourceVersion() != laptop.GetResourceVersion() || got.Object["status"] != nil {
			t.Fatalf("expected an unchanged member without status: %+v, %v", got, err)
		}
	})
	ctx := base.WithEnvironment(t.Context(), compose.Sequential{New(), check})
	for _, want := range []base.State{base.Pending, base.Converged} {
		if got, err := host.Reconcile(ctx); err != nil || got.State != want {
			t.Fatalf("definitions: want %v, got %+v, %v", want, got, err)
		}
	}
}
