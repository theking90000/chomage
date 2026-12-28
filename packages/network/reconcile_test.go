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
	"github.com/theking90000/chomage/packages/cryptography"
	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/packages/resources/server"
)

type observer struct{ ctx context.Context }

func (o *observer) Reconcile(ctx context.Context) (base.Result, error) {
	o.ctx = ctx
	return base.Result{State: base.Converged}, nil
}

func TestPublishedViews(t *testing.T) {
	identity, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	var host server.Reconciler
	defer host.Destroy()
	var reader observer
	root := server.WithChild(credentials.WithIdentities(t.Context(), identity), compose.Group{New(), credentials.New(), &reader})
	pass := func(want base.State) {
		t.Helper()
		if got, err := host.Reconcile(root); err != nil || got.State != want {
			t.Fatalf("want %v, got %+v: %v", want, got, err)
		}
	}
	pass(base.Pending)
	pass(base.Converged)
	ctx := credentials.WithIdentities(reader.ctx) // Readers cannot decrypt peer keys.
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
	create(members, "NetworkMember", "laptop", map[string]any{
		"network": "backbone", "address": "10.68.0.2", "key": "laptop-wireguard",
	})
	pass(base.Blocked)
	if _, err := Current(ctx, "laptop"); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("missing network: %v", err)
	}

	create(networks, "Network", "backbone", map[string]any{"subnet": "10.68.0.0/24"})
	create(networks, "Network", "other", map[string]any{"subnet": "10.68.0.0/24"})
	create(members, "NetworkMember", "beacon", map[string]any{
		"network": "backbone", "address": "10.68.0.1", "key": "beacon-wireguard",
		"endpoint": "192.0.2.10:51820",
	})
	keys := schema.GroupVersionResource{Group: "credentials.chomage.dev", Version: "v1", Resource: "credentials"}
	newKey := func() (map[string]any, string) {
		t.Helper()
		key, err := ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		private := append(base64.StdEncoding.AppendEncode(nil, key.Bytes()), '\n')
		encrypted, err := cryptography.Encrypt(private, identity.Recipient())
		if err != nil {
			t.Fatal(err)
		}
		return map[string]any{"encrypted": base64.StdEncoding.EncodeToString(encrypted)}, base64.StdEncoding.EncodeToString(key.PublicKey().Bytes())
	}
	spec, _ := newKey()
	create(keys, "Credential", "laptop-wireguard", spec)
	spec, public := newKey()
	key := create(keys, "Credential", "beacon-wireguard", spec)
	client := api.Resource(members)
	get := func(name string) *unstructured.Unstructured {
		t.Helper()
		o, err := client.Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	pass(base.Pending)
	original := get("laptop")
	pass(base.Converged)
	if get("laptop").GetResourceVersion() != original.GetResourceVersion() {
		t.Fatal("rewrote unchanged status")
	}
	a, err := Current(ctx, "laptop")
	if err != nil || a.Key != "laptop-wireguard" || len(a.Topology.Peers) != 1 || a.Topology.Peers[0].Endpoint != "192.0.2.10:51820" {
		t.Fatalf("laptop: %+v, %v", a, err)
	}
	b, err := Current(ctx, "beacon")
	if err != nil || b.Revision == "" || b.Revision != a.Revision || b.PublicKey != public || a.Topology.Peers[0].PublicKey != public {
		t.Fatalf("beacon: %+v, %v", b, err)
	}

	key.Object["spec"], public = newKey()
	if _, err := api.Resource(keys).Update(ctx, key, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	pass(base.Pending)
	pass(base.Converged)
	rotated, err := Current(ctx, "laptop")
	if err != nil || rotated.Revision == a.Revision || len(rotated.Topology.Peers) != 1 || rotated.Topology.Peers[0].PublicKey != public {
		t.Fatalf("after key rotation: %+v, %v", rotated, err)
	}

	// Only one member has the new revision after an interrupted publication.
	partial := get("laptop")
	partial.Object["status"] = original.Object["status"]
	if _, err := client.UpdateStatus(ctx, partial, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := Current(ctx, "beacon"); !errors.Is(err, ErrIncomplete) {
		t.Fatal("served a partially published network")
	}
	pass(base.Pending)
	pass(base.Converged)

	beacon := get("beacon")
	beacon.Object["spec"].(map[string]any)["network"] = "other"
	if _, err := client.Update(ctx, beacon, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := Current(ctx, "laptop"); !errors.Is(err, ErrIncomplete) {
		t.Fatal("served stale membership")
	}
	pass(base.Pending)
	pass(base.Converged)
	after, err := Current(ctx, "laptop")
	if err != nil || after.Revision == rotated.Revision || len(after.Topology.Peers) != 0 {
		t.Fatalf("after moving the peer: %+v, %v", after, err)
	}
	moved, err := Current(ctx, "beacon")
	if err != nil || moved.Network != "other" || len(moved.Topology.Peers) != 0 {
		t.Fatalf("moved member: %+v, %v", moved, err)
	}
	if err := api.Resource(keys).Delete(ctx, "beacon-wireguard", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	pass(base.Pending)
	pass(base.Blocked)
	if get("beacon").Object["status"] != nil || get("laptop").Object["status"] == nil {
		t.Fatal("missing Credential must invalidate only the affected network")
	}
}
