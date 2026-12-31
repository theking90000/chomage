package main

import (
	"testing"

	cache "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	xds "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"
	kt "k8s.io/client-go/testing"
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

func TestRouteAPIs(t *testing.T) {
	r, add := transportFixture(t)
	ctx := t.Context()
	spec := transportSpec("office", 8080)
	spec["hostnames"] = []any{"web.example.org"}
	add(routes, "HTTPRoute", "web", spec)
	add(tcpRoutes, "TCPRoute", "tcp", transportSpec("office", 5353))
	add(udpRoutes, "UDPRoute", "udp", transportSpec("office", 5353))
	tls := transportSpec("office", 8883)
	tls["hostnames"] = []any{"mqtt.example.org"}
	add(tlsRoutes, "TLSRoute", "tls", tls)
	var missing string
	var failure error
	r.client.(*fake.FakeDynamicClient).PrependReactor("list", "*", func(a kt.Action) (bool, runtime.Object, error) {
		if a.GetResource().Resource != missing {
			return false, nil, nil
		}
		if failure != nil {
			return true, nil, failure
		}
		return true, nil, apierrors.NewNotFound(a.GetResource().GroupResource(), "")
	})
	for _, missing = range []string{"udproutes", "tcproutes", "httproutes", "tlsroutes", ""} {
		_, err := r.Reconcile(ctx)
		check(t, err)
		snap, err := r.cache.GetSnapshot("node")
		check(t, err)
		want := 3
		if missing == "" {
			want = 4
		}
		if got := len(snap.GetResources(xds.ListenerType)); got != want {
			t.Fatalf("missing %q: got %d listeners, want %d", missing, got, want)
		}
	}
	missing = "udproutes"
	failure = apierrors.NewServiceUnavailable("retry")
	_, err := r.Reconcile(ctx)
	if !apierrors.IsServiceUnavailable(err) {
		t.Fatal(err)
	}
	snap, err := r.cache.GetSnapshot("node")
	check(t, err)
	if len(snap.GetResources(xds.ListenerType)) != 4 {
		t.Fatal("temporary outage withdrew listeners")
	}
}

func TestTransportRevocationDuringEdgeOutage(t *testing.T) {
	r, add := transportFixture(t)
	ctx := t.Context()
	spec := transportSpec("office", 5353)
	spec["rules"].([]any)[0].(object)["backendRefs"].([]any)[0].(object)["namespace"] = "shared"
	add(tcpRoutes, "TCPRoute", "tcp", spec)
	add(udpRoutes, "UDPRoute", "udp", transportSpec("office", 5353))
	shared := func(g schema.GroupVersionResource, kind, name string, spec object) {
		_, err := r.client.Resource(g).Namespace("shared").Create(ctx, &u.Unstructured{Object: object{
			"apiVersion": g.GroupVersion().String(), "kind": kind, "metadata": object{"name": name, "namespace": "shared"}, "spec": spec}}, meta.CreateOptions{})
		check(t, err)
	}
	shared(services, "Service", "dns", object{"ports": []any{object{"port": int64(53), "protocol": "TCP"}}})
	shared(grants, "ReferenceGrant", "allow", object{
		"from": []any{object{"group": group, "kind": "TCPRoute", "namespace": "apps"}},
		"to":   []any{object{"group": "", "kind": "Service"}}})
	run := func() { _, err := r.Reconcile(ctx); check(t, err) }
	run()
	acknowledge(t, r, "node")
	run()
	rules := func() []u.Unstructured {
		list, err := r.client.Resource(firewallRules).List(ctx, meta.ListOptions{})
		check(t, err)
		return list.Items
	}
	if len(rules()) != 2 {
		t.Fatal("expected TCP and UDP")
	}
	check(t, r.client.Resource(grants).Namespace("shared").Delete(ctx, "allow", meta.DeleteOptions{}))
	r.client.(*fake.FakeDynamicClient).PrependReactor("list", "edges", func(kt.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewNotFound(edges.GroupResource(), "")
	})
	run()
	snap, err := r.cache.GetSnapshot("node")
	check(t, err)
	if len(snap.GetResources(xds.ListenerType)) != 1 {
		t.Fatal("expected only UDP listener")
	}
	if got := rules(); len(got) != 1 || got[0].Object["spec"].(object)["protocol"] != "udp" {
		t.Fatalf("expected only UDP firewall rule: %v", got)
	}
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

func TestDNSPolicyAcrossPorts(t *testing.T) {
	for _, first := range []schema.GroupVersionResource{routes, tlsRoutes} {
		t.Run(first.Resource, func(t *testing.T) {
			r, add := transportFixture(t)
			ctx := t.Context()
			spec := transportSpec("office", 8080)
			spec["hostnames"] = []any{"shared.example.org"}
			kind := "HTTPRoute"
			if first == tlsRoutes {
				kind = "TLSRoute"
			}
			api := r.client.Resource(first).Namespace("apps")
			_, err := api.Create(ctx, &u.Unstructured{Object: object{
				"apiVersion": group + "/v1", "kind": kind,
				"metadata": object{"name": "a", "namespace": "apps", "annotations": object{"ingress.chomage.dev/dns": "false"}},
				"spec":     spec}}, meta.CreateOptions{})
			check(t, err)
			other := transportSpec("office", 8883)
			other["hostnames"] = []any{"shared.example.org", "other.example.org"}
			add(tlsRoutes, "TLSRoute", "b", other)
			_, err = r.Reconcile(ctx)
			check(t, err)
			route, err := r.client.Resource(tlsRoutes).Namespace("apps").Get(ctx, "b", meta.GetOptions{})
			check(t, err)
			checkRejected(t, route, "HostnameConflict")
			dns, err := r.client.Resource(bindings).List(ctx, meta.ListOptions{})
			check(t, err)
			if len(dns.Items) > 0 {
				t.Fatal("unexpected DNS publication", dns.Items)
			}
		})
	}
}

func TestDNSRequiresAuthorizedBackend(t *testing.T) {
	r, add := transportFixture(t)
	ctx := t.Context()
	for _, kind := range []string{"HTTPRoute", "TLSRoute"} {
		spec := transportSpec("office", 8883)
		resource := tlsRoutes
		if kind == "HTTPRoute" {
			resource = routes
			spec = transportSpec("office", 8080)
		}
		spec["hostnames"] = []any{"shared.example.org"}
		spec["rules"].([]any)[0].(object)["backendRefs"].([]any)[0].(object)["namespace"] = "shared"
		add(resource, kind, "denied", spec)
	}
	verify := func(want int) {
		t.Helper()
		_, err := r.Reconcile(ctx)
		check(t, err)
		dns, err := r.client.Resource(bindings).List(ctx, meta.ListOptions{})
		check(t, err)
		if len(dns.Items) != want {
			t.Fatalf("got %d bindings, want %d", len(dns.Items), want)
		}
	}
	verify(0)
	for _, resource := range []schema.GroupVersionResource{routes, tlsRoutes} {
		obj, err := r.client.Resource(resource).Namespace("apps").Get(ctx, "denied", meta.GetOptions{})
		check(t, err)
		parents, _, _ := u.NestedSlice(obj.Object, "status", "parents")
		got := map[string]any{}
		for _, raw := range parents[0].(object)["conditions"].([]any) {
			condition := raw.(object)
			got[condition["type"].(string)] = condition["status"]
		}
		if got["ResolvedRefs"] != "False" || got["DNSReady"] != "False" {
			t.Fatal(got)
		}
	}
	allowed := transportSpec("office", 9443)
	allowed["hostnames"] = []any{"shared.example.org"}
	add(tlsRoutes, "TLSRoute", "valid", allowed)
	verify(1)
	check(t, r.client.Resource(tlsRoutes).Namespace("apps").Delete(ctx, "valid", meta.DeleteOptions{}))
	verify(0)
}
