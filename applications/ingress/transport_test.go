package main

import (
	"testing"

	cache "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	xds "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func transportFixture(t *testing.T) (*reconciler, func(schema.GroupVersionResource, string, string, object)) {
	t.Helper()
	c := client()
	r := &reconciler{client: c, cache: cache.NewSnapshotCache(false, cache.IDHash{}, nil), firewallSources: []any{"10.0.0.0/8"}}
	add := func(g schema.GroupVersionResource, kind, name string, spec object) {
		t.Helper()
		item := &u.Unstructured{Object: object{"apiVersion": g.GroupVersion().String(), "kind": kind, "spec": spec}}
		item.SetName(name)
		item.SetNamespace("apps")
		if g == edges {
			item.SetNamespace("")
			item.Object["status"] = object{"members": []any{observation("node", "192.0.2.1")}}
		}
		_, err := c.Resource(g).Namespace(item.GetNamespace()).Create(t.Context(), item, meta.CreateOptions{})
		check(t, err)
	}
	for _, name := range []string{"office", "overlap"} {
		add(edges, "Edge", name, object{"members": []any{object{"machine": "node"}}})
	}
	add(services, "Service", "dns", object{"ports": []any{
		object{"port": int64(53), "protocol": "TCP", "name": "tcp"},
		object{"port": int64(53), "protocol": "UDP", "name": "udp"},
	}})
	return r, add
}

func transportSpec(edge string, port int64) object {
	return object{
		"parentRefs": []any{object{"group": edges.Group, "kind": "Edge", "name": edge, "port": port}},
		"rules":      []any{object{"backendRefs": []any{object{"name": "dns", "port": int64(53)}}}},
	}
}

func TestTransportSockets(t *testing.T) {
	r, add := transportFixture(t)
	ctx := t.Context()
	add(tcpRoutes, "TCPRoute", "a", transportSpec("office", 5353))
	add(tcpRoutes, "TCPRoute", "b", transportSpec("overlap", 5353))
	add(udpRoutes, "UDPRoute", "udp", transportSpec("office", 5353))
	add(udpRoutes, "UDPRoute", "reserved", transportSpec("office", 4789))
	verify := func(count int) {
		t.Helper()
		_, err := r.Reconcile(ctx)
		check(t, err)
		snap, err := r.cache.GetSnapshot("node")
		check(t, err)
		if len(snap.GetResources(xds.ListenerType)) != count || len(snap.GetResources(xds.ClusterType)) != count {
			t.Fatal(snap.GetResources(xds.ListenerType))
		}
		rules, err := r.client.Resource(firewallRules).List(ctx, meta.ListOptions{})
		check(t, err)
		if len(rules.Items) != count {
			t.Fatal(rules.Items)
		}
		for _, item := range rules.Items {
			spec := item.Object["spec"].(object)
			if spec["ports"].([]any)[0] != int64(5353) || count == 1 && spec["protocol"] != "tcp" {
				t.Fatal(spec)
			}
		}
	}
	_, err := r.Reconcile(ctx)
	check(t, err)
	acknowledge(t, r, "node")
	verify(2)
	tcp := r.client.Resource(tcpRoutes).Namespace("apps")
	udp := r.client.Resource(udpRoutes).Namespace("apps")
	b, err := tcp.Get(ctx, "b", meta.GetOptions{})
	check(t, err)
	checkRejected(t, b, "PortConflict")
	reserved, err := udp.Get(ctx, "reserved", meta.GetOptions{})
	check(t, err)
	checkRejected(t, reserved, "UnsupportedValue")
	check(t, udp.Delete(ctx, "udp", meta.DeleteOptions{}))
	check(t, tcp.Delete(ctx, "a", meta.DeleteOptions{}))
	verify(1)
	check(t, tcp.Delete(ctx, "b", meta.DeleteOptions{}))
	verify(0)
}

func TestTLSRoutePassthrough(t *testing.T) {
	r, add := transportFixture(t)
	ctx := t.Context()
	for name, host := range map[string]string{"a": "one.example.org", "b": "two.example.org", "c": "*.example.org"} {
		spec := transportSpec("office", 443)
		delete(spec["parentRefs"].([]any)[0].(object), "port")
		spec["hostnames"] = []any{host}
		add(tlsRoutes, "TLSRoute", name, spec)
	}
	add(tcpRoutes, "TCPRoute", "raw", transportSpec("overlap", 443))
	_, err := r.Reconcile(ctx)
	check(t, err)
	snap, err := r.cache.GetSnapshot("node")
	check(t, err)
	if len(snap.GetResources(xds.ListenerType)) != 1 || len(snap.GetResources(xds.SecretType)) != 0 {
		t.Fatal("expected one TLS socket without local keys")
	}
	for g, name := range map[schema.GroupVersionResource]string{tlsRoutes: "c", tcpRoutes: "raw"} {
		route, err := r.client.Resource(g).Namespace("apps").Get(ctx, name, meta.GetOptions{})
		check(t, err)
		checkRejected(t, route, "PortConflict")
	}
	dns, err := r.client.Resource(bindings).List(ctx, meta.ListOptions{})
	check(t, err)
	if len(dns.Items) != 2 {
		t.Fatal(dns.Items)
	}
	certs, err := r.client.Resource(certificates).Namespace(ns).List(ctx, meta.ListOptions{})
	check(t, err)
	if len(certs.Items) != 0 {
		t.Fatal("passthrough requested a certificate")
	}
}
