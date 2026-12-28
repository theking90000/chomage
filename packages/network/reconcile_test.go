package network

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"testing"

	"filippo.io/age"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/credentials"
	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/packages/resources/server"
)

type consumer func(context.Context)

func (f consumer) Reconcile(ctx context.Context) (base.Result, error) {
	f(ctx)
	return base.Result{State: base.Converged}, nil
}

func TestCurrentFromDeclarations(t *testing.T) {
	identity, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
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
				"apiVersion": gvr.GroupVersion().String(), "kind": kind, "metadata": map[string]any{"name": name}, "spec": spec,
			}}, metav1.CreateOptions{})
			if err != nil {
				t.Fatal(err)
			}
			return o
		}
		laptop := create(members, "NetworkMember", "laptop", map[string]any{
			"network": "backbone", "address": "10.68.0.2", "key": "laptop-wireguard",
		})
		if _, err := Current(ctx, "laptop"); !errors.Is(err, ErrIncomplete) {
			t.Fatalf("missing network: %v", err)
		}

		create(networks, "Network", "backbone", map[string]any{"subnet": "10.68.0.0/24"})
		create(networks, "Network", "other", map[string]any{"subnet": "10.68.0.0/24"})
		beacon := create(members, "NetworkMember", "beacon", map[string]any{
			"network": "backbone", "address": "10.68.0.1", "key": "beacon-wireguard",
			"endpoint": "192.0.2.10:51820",
		})
		keys := schema.GroupVersionResource{Group: "credentials.chomage.dev", Version: "v1", Resource: "credentials"}
		seal := func(name string) (map[string]any, string) {
			t.Helper()
			key, err := ecdh.X25519().GenerateKey(rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			encrypted, err := credentials.Seal(ctx, credentials.Ref{Name: name}, key.Bytes(), identity.Recipient())
			if err != nil {
				t.Fatal(err)
			}
			return map[string]any{"encrypted": encrypted}, base64.StdEncoding.EncodeToString(key.PublicKey().Bytes())
		}
		spec, _ := seal("laptop-wireguard")
		create(keys, "Credential", "laptop-wireguard", spec)
		spec, public := seal("beacon-wireguard")
		key := create(keys, "Credential", "beacon-wireguard", spec)
		if _, err := Current(credentials.WithIdentities(ctx), "laptop"); err == nil {
			t.Fatal("derived a view without decryption access")
		}
		// No reconciliation pass between declaration changes and reads.
		a, err := Current(ctx, "laptop")
		if err != nil || a.Key != "laptop-wireguard" || len(a.Topology.Peers) != 1 || a.Topology.Peers[0].Endpoint != "192.0.2.10:51820" {
			t.Fatalf("laptop: %+v, %v", a, err)
		}
		b, err := Current(ctx, "beacon")
		if err != nil || b.Revision == "" || b.Revision != a.Revision || b.PublicKey != public || a.Topology.Peers[0].PublicKey != public {
			t.Fatalf("beacon: %+v, %v", b, err)
		}

		key.Object["spec"], public = seal("beacon-wireguard")
		if _, err := api.Resource(keys).Update(ctx, key, metav1.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
		rotated, err := Current(ctx, "laptop")
		if err != nil || rotated.Revision == a.Revision || len(rotated.Topology.Peers) != 1 || rotated.Topology.Peers[0].PublicKey != public {
			t.Fatalf("after key rotation: %+v, %v", rotated, err)
		}

		client := api.Resource(members)
		beacon.Object["spec"].(map[string]any)["network"] = "other"
		if _, err := client.Update(ctx, beacon, metav1.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
		after, err := Current(ctx, "laptop")
		if err != nil || after.Revision == rotated.Revision || len(after.Topology.Peers) != 0 {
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
	ctx := credentials.WithIdentities(t.Context(), identity)
	ctx = server.WithChild(ctx, compose.Sequential{compose.Group{New(), credentials.New()}, check})
	for _, want := range []base.State{base.Pending, base.Converged} {
		if got, err := host.Reconcile(ctx); err != nil || got.State != want {
			t.Fatalf("definitions: want %v, got %+v, %v", want, got, err)
		}
	}
}
