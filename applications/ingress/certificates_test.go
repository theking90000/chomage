package main

import (
	"encoding/base64"
	"errors"
	"testing"

	cache "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	xds "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	kt "k8s.io/client-go/testing"
	"k8s.io/client-go/util/cert"
)

func TestSharedCertificateLifecycle(t *testing.T) {
	c := client()
	ctx := t.Context()
	r := reconciler{client: c, cache: cache.NewSnapshotCache(false, cache.IDHash{}, nil)}
	create := func(g schema.GroupVersionResource, kind, namespace, name string, fields object) {
		t.Helper()
		obj := &u.Unstructured{Object: fields}
		obj.SetAPIVersion(g.GroupVersion().String())
		obj.SetKind(kind)
		obj.SetName(name)
		obj.SetNamespace(namespace)
		_, err := c.Resource(g).Namespace(namespace).Create(ctx, obj, meta.CreateOptions{})
		check(t, err)
	}
	run := func() { t.Helper(); _, err := r.Reconcile(ctx); check(t, err) }
	ready := func(namespace, name, host string) {
		t.Helper()
		api := c.Resource(certificates).Namespace(namespace)
		obj, err := api.Get(ctx, name, meta.GetOptions{})
		check(t, err)
		obj.Object["status"] = object{"reason": "Ready", "observedGeneration": obj.GetGeneration()}
		_, err = api.UpdateStatus(ctx, obj, meta.UpdateOptions{})
		check(t, err)
		secret, _, _ := u.NestedString(obj.Object, "spec", "secretName")
		crt, key, err := cert.GenerateSelfSignedCertKey(host, nil, nil)
		check(t, err)
		create(secrets, "Secret", namespace, secret, object{"data": object{"tls.crt": base64.StdEncoding.EncodeToString(crt), "tls.key": base64.StdEncoding.EncodeToString(key)}})
	}
	auto := func(host string, want bool) {
		t.Helper()
		_, err := c.Resource(certificates).Namespace(ns).Get(ctx, hostnameID(host), meta.GetOptions{})
		if (want && err != nil) || (!want && !apierrors.IsNotFound(err)) {
			t.Fatalf("automatic %s wanted %t: %v", host, want, err)
		}
	}
	const first = "one.example.com"
	const second = "two.example.com"
	const wildcard = "*.example.com"
	create(edges, "Edge", "", "public", object{"spec": object{"members": []any{object{"machine": "node"}}}, "status": object{"members": []any{observation("node", "192.0.2.1")}}})
	create(services, "Service", "apps", "web", object{"spec": object{"ports": []any{object{"port": int64(80), "protocol": "TCP"}}}})
	route := func(host string) {
		create(routes, "HTTPRoute", "apps", host, object{"spec": object{"parentRefs": []any{object{"namespace": ns, "name": "public"}}, "hostnames": []any{host}, "rules": []any{object{"backendRefs": []any{object{"name": "web", "port": int64(80)}}}}}})
	}
	route(first)
	run()
	auto(first, true)
	ready(ns, hostnameID(first), first)
	run()
	create(certificates, "Certificate", ns, "wildcard", object{"spec": object{"dnsNames": []any{wildcard}, "secretName": "shared"}})
	route(second)
	run()
	auto(first, true)
	auto(second, false)
	snapshot, err := r.cache.GetSnapshot("node")
	check(t, err)
	if snapshot.GetResources(xds.SecretType)[ns+"/"+hostnameID(first)] == nil {
		t.Fatal("dropped working automatic key while wildcard pending")
	}
	// A failed observation must leave the entire working snapshot intact.
	outage := func(name, verb, resource string, failure error) {
		t.Run(name, func(t *testing.T) {
			fail := true
			c.PrependReactor(verb, resource, func(a kt.Action) (bool, runtime.Object, error) {
				if fail && a.GetSubresource() == "" {
					fail = false
					return true, nil, failure
				}
				return false, nil, nil
			})
			_, err := r.Reconcile(ctx)
			if !errors.Is(err, failure) {
				t.Errorf("expected %v, got %v", failure, err)
			}
			after, err := r.cache.GetSnapshot("node")
			check(t, err)
			if after != snapshot {
				t.Error("replaced working snapshot after API failure")
			}
			auto(first, true)
		})
	}
	unavailable := apierrors.NewServiceUnavailable("temporary outage")
	// The pending wildcard still depends on the automatic fallback key.
	outage("FallbackSecretUnavailable", "get", "secrets", unavailable)
	outage("ServiceUnavailable", "get", "services", unavailable)
	outage("EndpointSliceUnavailable", "list", "endpointslices", unavailable)
	outage("DNSBindingUnavailable", "get", "dnsbindings", unavailable)
	outage("DNSBindingPruneUnavailable", "list", "dnsbindings", unavailable)
	outage("CertificateListUnavailable", "list", "certificates", unavailable)
	outage("ReferenceGrantUnavailable", "list", "referencegrants", unavailable)
	ready(ns, "wildcard", wildcard)
	outage("GatewayConflict", "update", "gateways", apierrors.NewConflict(gateways.GroupResource(), "public", errors.New("concurrent update")))
	outage("GatewayUnavailable", "update", "gateways", unavailable)
	run()
	snapshot, err = r.cache.GetSnapshot("node")
	check(t, err)
	keys := snapshot.GetResources(xds.SecretType)
	if len(keys) != 1 || keys[ns+"/shared"] == nil {
		t.Fatal("expected a single shared key")
	}
	gateway, err := c.Resource(gateways).Namespace(ns).Get(ctx, "public", meta.GetOptions{})
	check(t, err)
	listeners, _, _ := u.NestedSlice(gateway.Object, "spec", "listeners")
	if len(listeners) != 3 {
		t.Fatal("missing HTTPS listeners")
	}
	for _, raw := range listeners[1:] {
		refs, _, _ := u.NestedSlice(raw.(object), "tls", "certificateRefs")
		if refs[0].(object)["name"] != "shared" {
			t.Fatal("incorrect Gateway reference")
		}
	}
	auto(first, true)
	r.acks.streams = map[*streamState]bool{{node: "node", versions: map[string]string{xds.ListenerType: snapshot.GetVersion(xds.ListenerType), xds.ClusterType: snapshot.GetVersion(xds.ClusterType), xds.SecretType: snapshot.GetVersion(xds.SecretType)}}: true}
	run()
	auto(first, false)
	auto(second, false)
	check(t, c.Resource(certificates).Namespace(ns).Delete(ctx, "wildcard", meta.DeleteOptions{}))
	run()
	auto(first, true)
	auto(second, true)
}

func TestCertificateAuthorizationAndPrecedence(t *testing.T) {
	c := client()
	ctx := t.Context()
	host := "one.example.com"
	add := func(namespace, name, pattern string) {
		_, err := c.Resource(certificates).Namespace(namespace).Create(ctx, &u.Unstructured{Object: object{"apiVersion": "certs.chomage.dev/v1", "kind": "Certificate", "metadata": object{"namespace": namespace, "name": name}, "spec": object{"secretName": name, "dnsNames": []any{pattern}}}}, meta.CreateOptions{})
		check(t, err)
	}
	choose := func(host string) (secretRef, error) {
		p := pass{class: gatewayClass(), reconciler: &reconciler{client: c}, Context: ctx, wanted: map[schema.GroupVersionResource]map[string]bool{}}
		p.tlsIndex = p.discoverCertificates(&u.UnstructuredList{})
		err := p.certificate(&site{host: host})
		return p.tlsIndex.selected[host], err
	}
	add(ns, "wild", "*.example.com")
	add("other", "exact", host)
	local := secretRef{ns, "wild"}
	if ref, _ := choose(host); ref != local {
		t.Fatalf("ungranted Secret selected: %v", ref)
	}
	for _, name := range []string{"example.com", "a.b.example.com"} {
		if ref, _ := choose(name); ref.name != hostnameID(name) {
			t.Fatalf("wildcard covered %s", name)
		}
	}
	grant := &u.Unstructured{Object: object{"apiVersion": group + "/v1", "kind": "ReferenceGrant", "metadata": object{"namespace": "other", "name": "share"}, "spec": object{
		"from": []any{object{"group": group, "kind": "Gateway", "namespace": ns}},
		"to":   []any{object{"group": "", "kind": "Secret", "name": "exact"}},
	}}}
	api := c.Resource(grants).Namespace("other")
	_, err := api.Create(ctx, grant, meta.CreateOptions{})
	check(t, err)
	if ref, _ := choose(host); ref != (secretRef{"other", "exact"}) {
		t.Fatalf("expected granted exact Secret: %v", ref)
	}
	check(t, api.Delete(ctx, "share", meta.DeleteOptions{}))
	if ref, _ := choose(host); ref != local {
		t.Fatal("grant withdrawal ignored")
	}
	add(ns, "another", "*.example.com")
	if _, err := choose(host); !errors.Is(err, errAmbiguous) {
		t.Fatalf("expected ambiguity, got %v", err)
	}
}
