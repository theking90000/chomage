package main

import (
	"reflect"
	"testing"

	cache "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	kt "k8s.io/client-go/testing"
)

func TestSharedMachineFirewallCleanup(t *testing.T) {
	ctx := t.Context()
	c := client()
	api := c.Resource(firewallRules)
	r := &reconciler{client: c, cache: cache.NewSnapshotCache(false, cache.IDHash{}, nil)}
	run := func(m machine) error {
		nodes := map[string]machine{"office": m}
		check(t, r.publish(ctx, nodes))
		p := pass{reconciler: r, Context: ctx, role: ingressRole(), wanted: map[schema.GroupVersionResource]map[string]bool{}}
		if len(r.firewallSources) == 0 {
			_, err := r.Reconcile(ctx)
			return err
		}
		return p.firewall(nodes)
	}
	verify := func(ports ...any) {
		t.Helper()
		obj, err := api.Get(ctx, "ingress-office", meta.GetOptions{})
		if len(ports) == 0 && apierrors.IsNotFound(err) {
			return
		}
		check(t, err)
		got, _, _ := u.NestedSlice(obj.Object, "spec", "ports")
		if !reflect.DeepEqual(got, ports) {
			t.Fatalf("ports %v, want %v", got, ports)
		}
	}
	// Two Edges on separate addresses of one machine need different ports.
	m := machine{"192.0.2.1": {{host: "a.example.org"}}, "192.0.2.2": {{host: "b.example.org", tls: true, key: []byte("key"), cert: []byte("cert"), secret: "tls"}}}
	check(t, run(m))
	verify()
	r.firewallSources = []any{"10.0.0.0/8"}
	check(t, run(m))
	verify(int64(80), int64(443))
	delete(m, "192.0.2.2")
	check(t, run(m))
	verify(int64(80))
	m["192.0.2.1"][0].port = 8080
	check(t, run(m))
	verify(int64(8080))
	r.firewallSources = nil
	check(t, run(m))
	verify()

	// Even a matching label cannot authorize adoption or deletion.
	manual := &u.Unstructured{Object: object{"apiVersion": firewallRules.GroupVersion().String(), "kind": "FirewallRule", "metadata": object{"name": "ingress-office", "labels": object{owner: "true"}}, "spec": object{"ports": []any{int64(8080)}}}}
	_, err := api.Create(ctx, manual, meta.CreateOptions{})
	check(t, err)
	r.firewallSources = []any{"0.0.0.0/0"}
	if err := run(m); err == nil {
		t.Fatal("adopted an independent rule")
	}
	check(t, run(machine{}))
	verify(int64(8080))
}

func TestFirewallAPIUnavailable(t *testing.T) {
	c := client()
	r := reconciler{client: c, cache: cache.NewSnapshotCache(false, cache.IDHash{}, nil)}
	failure := apierrors.NewNotFound(firewallRules.GroupResource(), "")
	c.PrependReactor("list", "firewallrules", func(kt.Action) (bool, runtime.Object, error) { return true, nil, failure })
	_, err := r.Reconcile(t.Context())
	check(t, err)
	r.firewallSources = []any{"0.0.0.0/0"}
	if _, err := r.Reconcile(t.Context()); !apierrors.IsNotFound(err) {
		t.Fatalf("missing firewall API: %v", err)
	}
	failure = apierrors.NewServiceUnavailable("retry")
	if _, err := r.Reconcile(t.Context()); !apierrors.IsServiceUnavailable(err) {
		t.Fatalf("lost transient API failure: %v", err)
	}
}

func TestFirewallSources(t *testing.T) {
	sources, err := parseFirewallSources("10.0.0.0/8,192.0.2.0/24")
	check(t, err)
	if !reflect.DeepEqual(sources, []any{"10.0.0.0/8", "192.0.2.0/24"}) {
		t.Fatal(sources)
	}
	for _, value := range []string{"::/0", "192.0.2.1/24", "0.0.0.0/0,0.0.0.0/0", "bad"} {
		if _, err := parseFirewallSources(value); err == nil {
			t.Fatalf("accepted %q", value)
		}
	}
}
