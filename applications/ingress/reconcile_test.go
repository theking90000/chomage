package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	cache "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	xds "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/controller"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"
	kt "k8s.io/client-go/testing"
	"k8s.io/client-go/util/cert"
	"k8s.io/utils/ptr"
	gw "sigs.k8s.io/gateway-api/apis/v1"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func gatewayClass() *u.Unstructured {
	return &u.Unstructured{Object: object{"apiVersion": group + "/v1", "kind": "GatewayClass", "metadata": object{"name": "chomage", "uid": "class-uid"}, "spec": object{"controllerName": controllerName}}}
}

func client() *fake.FakeDynamicClient {
	return fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		firewallRules: "FirewallRuleList", edges: "EdgeList", classes: "GatewayClassList", gateways: "GatewayList", routes: "HTTPRouteList", services: "ServiceList", endpoints: "EndpointSliceList", grants: "ReferenceGrantList", certificates: "CertificateList", bindings: "DNSBindingList", secrets: "SecretList",
	}, gatewayClass())
}

func TestLateAPIsAndOverlappingEdges(t *testing.T) {
	for _, failure := range []string{"Edge discovery", "Gateway read"} {
		t.Run(failure, func(t *testing.T) { testRevocationDuringOutage(t, failure == "Gateway read") })
	}
}

func testRevocationDuringOutage(t *testing.T, gatewayFailure bool) {
	c := client()
	ctx := t.Context()
	missing := map[string]bool{"edges": true, "certificates": true, "dnsbindings": true}
	c.PrependReactor("*", "*", func(a kt.Action) (bool, runtime.Object, error) {
		if missing[a.GetResource().Resource] {
			return true, nil, apierrors.NewNotFound(a.GetResource().GroupResource(), "")
		}
		return false, nil, nil
	})
	r := reconciler{firewallSources: []any{"0.0.0.0/0"}, client: c, cache: cache.NewSnapshotCache(false, cache.IDHash{}, nil)}
	run := func() { t.Helper(); _, err := r.Reconcile(ctx); check(t, err) }
	run() // Record GatewayClass acceptance.
	if result, err := r.Reconcile(ctx); err != nil || result.State != base.Blocked {
		t.Fatal("missing Edge API blocked installation", err)
	}
	delete(missing, "edges")
	run()

	add := func(g schema.GroupVersionResource, kind, namespace, name string, fields object) {
		t.Helper()
		item := &u.Unstructured{Object: fields}
		item.SetAPIVersion(g.GroupVersion().String())
		item.SetKind(kind)
		item.SetName(name)
		item.SetNamespace(namespace)
		_, err := c.Resource(g).Namespace(namespace).Create(ctx, item, meta.CreateOptions{})
		check(t, err)
	}
	for _, edge := range []string{"internet", "fast"} {
		members := []any{object{"machine": "storage"}}
		observations := []any{observation("storage", "192.0.2.1")}
		if edge == "internet" {
			members = append(members, object{"machine": "vps"})
			observations = append(observations, observation("vps", "192.0.2.2"))
		}
		add(edges, "Edge", "", edge, object{"spec": object{"members": members}, "status": object{"members": observations}})
		target := "apps"
		if edge == "internet" {
			target = "shared"
			add(grants, "ReferenceGrant", "shared", "allow", object{"spec": object{
				"from": []any{object{"group": group, "kind": "HTTPRoute", "namespace": "apps"}},
				"to":   []any{object{"group": "", "kind": "Service", "name": "internet"}},
			}})
		}
		add(services, "Service", target, edge, object{"spec": object{"ports": []any{object{"port": int64(80), "protocol": "TCP"}}}})
		add(endpoints, "EndpointSlice", target, edge, object{"metadata": object{"labels": object{"kubernetes.io/service-name": edge}}, "ports": []any{object{"port": int64(8080)}}, "endpoints": []any{object{"addresses": []any{"10.0.0.1"}}}})
		add(routes, "HTTPRoute", "apps", edge, object{"spec": object{
			"parentRefs": []any{object{"name": edge, "namespace": ns}},
			"hostnames":  []any{edge + ".example.com"},
			"rules":      []any{object{"backendRefs": []any{object{"name": edge, "namespace": target, "port": int64(80)}}}},
		}})
	}
	// An oversized match on the same Edge must not block other routes
	// or create DNS and certificate requests for the rejected hostname.
	add(routes, "HTTPRoute", "apps", "oversized", object{"spec": object{
		"parentRefs": []any{object{"name": "internet", "namespace": ns}},
		"hostnames":  []any{"oversized.example.com"},
		"rules": []any{object{
			"matches":     []any{object{"path": object{"type": "RegularExpression", "value": `/\p{L}+`}}},
			"backendRefs": []any{object{"name": "internet", "port": int64(80)}},
		}},
	}})
	run()
	g, err := c.Resource(gateways).Namespace(ns).List(ctx, meta.ListOptions{})
	check(t, err)
	if len(g.Items) != 2 {
		t.Fatal("optional APIs blocked Gateway reconciliation")
	}
	verify := func(node string, listeners, clusters, keys int) {
		t.Helper()
		s, err := r.cache.GetSnapshot(node)
		check(t, err)
		for typ, want := range map[string]int{xds.ListenerType: listeners, xds.ClusterType: clusters, xds.SecretType: keys} {
			if got := len(s.GetResources(typ)); got != want || s.GetVersion(typ) == "" {
				t.Fatalf("%s %s got %d want %d", node, typ, got, want)
			}
		}
	}
	verify("storage", 1, 0, 0)
	verifyRules := func(want map[string][]any) {
		t.Helper()
		list, err := c.Resource(firewallRules).List(ctx, meta.ListOptions{})
		check(t, err)
		if len(list.Items) != len(want) {
			t.Fatalf("expected rules %v, got %v", want, list.Items)
		}
		for i := range list.Items {
			item := &list.Items[i]
			node, _, _ := u.NestedString(item.Object, "spec", "machine")
			spec := object{"machine": node, "protocol": "tcp", "ports": want[node], "sources": r.firewallSources}
			if !meta.IsControlledBy(item, gatewayClass()) || item.GetName() != "ingress-"+node || !reflect.DeepEqual(item.Object["spec"], spec) {
				t.Fatalf("unexpected firewall rule: %v", item)
			}
		}
	}
	http := []any{int64(80)}
	both := []any{int64(80), int64(443)}
	verifyRules(map[string][]any{"storage": http, "vps": http})
	delete(missing, "dnsbindings")
	run()
	dns, err := c.Resource(bindings).List(ctx, meta.ListOptions{})
	check(t, err)
	if len(dns.Items) != 2 {
		t.Fatal("DNS did not recover")
	}
	delete(missing, "certificates")
	run()
	for _, edge := range []string{"internet", "fast"} {
		host := edge + ".example.com"
		name := hostnameID(host)
		api := c.Resource(certificates).Namespace(ns)
		request, err := api.Get(ctx, name, meta.GetOptions{})
		check(t, err)
		request.Object["status"] = object{"reason": "Ready", "observedGeneration": int64(0)}
		_, err = api.UpdateStatus(ctx, request, meta.UpdateOptions{})
		check(t, err)
		crt, key, err := cert.GenerateSelfSignedCertKey(host, nil, nil)
		check(t, err)
		add(secrets, "Secret", ns, name, object{"data": object{"tls.crt": base64.StdEncoding.EncodeToString(crt), "tls.key": base64.StdEncoding.EncodeToString(key)}})
	}
	run()
	verify("storage", 2, 2, 2)
	verify("vps", 2, 1, 1)
	verifyRules(map[string][]any{"storage": both, "vps": both})
	for _, g := range []schema.GroupVersionResource{gateways, bindings, certificates} {
		items, err := (&pass{reconciler: &r}).api(g).List(ctx, meta.ListOptions{})
		check(t, err)
		if len(items.Items) != 2 {
			t.Fatal(g, len(items.Items))
		}
		for i := range items.Items {
			if !meta.IsControlledBy(&items.Items[i], gatewayClass()) {
				t.Fatal("missing GatewayClass owner", g)
			}
		}
	}
	c.ClearActions()
	run()
	// Revocation, certificate discovery and route resolution share one read.
	grantLists := 0
	for _, action := range c.Actions() {
		if action.Matches("list", "referencegrants") {
			grantLists++
			if action.GetNamespace() != "" {
				t.Errorf("scoped grant list in %q", action.GetNamespace())
			}
		}
		if action.GetVerb() != "get" && action.GetVerb() != "list" {
			t.Fatalf("wrote at convergence: %v", action)
		}
	}
	if grantLists != 1 {
		t.Fatalf("got %d ReferenceGrant lists, want 1", grantLists)
	}
	// Source restrictions must reach both machines even without Edge
	// discovery. Keep the last known ports and Envoy configuration.
	missing["edges"] = true
	r.firewallSources = []any{"10.0.0.0/8"}
	run()
	verify("vps", 2, 1, 1)
	verifyRules(map[string][]any{"storage": both, "vps": both})
	// A revoked grant must remove the foreign backend on both machines
	// without dropping the unrelated local Service or the listeners.
	before, err := r.cache.GetSnapshot("vps")
	check(t, err)
	check(t, c.Resource(grants).Namespace("shared").Delete(ctx, "allow", meta.DeleteOptions{}))
	if gatewayFailure {
		// Discovery succeeds, but a later API error prevents normal publication.
		delete(missing, "edges")
		failRead := true
		c.PrependReactor("get", "gateways", func(kt.Action) (bool, runtime.Object, error) {
			if failRead {
				return true, nil, apierrors.NewServiceUnavailable("Gateway read unavailable")
			}
			return false, nil, nil
		})
		if _, err := r.Reconcile(ctx); !apierrors.IsServiceUnavailable(err) {
			t.Fatalf("expected Gateway error, got %v", err)
		}
		failRead = false
	} else {
		run()
	}
	verify("vps", 2, 0, 1)
	verify("storage", 2, 1, 2)
	after, err := r.cache.GetSnapshot("vps")
	check(t, err)
	if before.GetVersion(xds.ListenerType) == after.GetVersion(xds.ListenerType) {
		t.Fatal("listener still references the revoked Service")
	}
	local, err := r.cache.GetSnapshot("storage")
	check(t, err)
	if local.GetResources(xds.ClusterType)["apps/fast/80"] == nil {
		t.Fatal("local Service withdrawn")
	}
	verifyRules(map[string][]any{"storage": both, "vps": both})
	delete(missing, "edges")
	r.firewallSources = []any{"0.0.0.0/0"}
	check(t, c.Resource(edges).Delete(ctx, "internet", meta.DeleteOptions{}))
	c.ClearActions()
	run()
	// The withdrawn machine must never become public, even briefly before deletion.
	for _, action := range c.Actions() {
		if action.Matches("update", "firewallrules") && action.(kt.UpdateAction).GetObject().(*u.Unstructured).GetName() == "ingress-vps" {
			t.Fatal("updated the withdrawn firewall rule before deleting it")
		}
	}
	verify("vps", 0, 0, 0)
	verify("storage", 2, 1, 1)
	verifyRules(map[string][]any{"storage": both})

	// The Gateway status limit must not constrain the xDS inventory.
	edge, err := c.Resource(edges).Get(ctx, "fast", meta.GetOptions{})
	check(t, err)
	var members, observations []any
	for i := 1; i <= 17; i++ {
		name := fmt.Sprintf("node-%d", i)
		members = append(members, object{"machine": name})
		observations = append(observations, observation(name, fmt.Sprintf("192.0.2.%d", i)))
	}
	edge.Object["spec"] = object{"members": members}
	edge.Object["status"] = object{"members": observations}
	_, err = c.Resource(edges).Update(ctx, edge, meta.UpdateOptions{})
	check(t, err)
	run()
	verify("node-17", 2, 1, 1)
	gateway, err := c.Resource(gateways).Namespace(ns).Get(ctx, "fast", meta.GetOptions{})
	check(t, err)
	addresses, _, _ := u.NestedSlice(gateway.Object, "status", "addresses")
	conditions, _, _ := u.NestedSlice(gateway.Object, "status", "conditions")
	if len(addresses) != 16 || len(conditions) != 3 || conditions[2].(object)["type"] != "AddressesTruncated" {
		t.Fatal(gateway.Object["status"])
	}
	// A conflicting Gateway leaves only its own machine uncertain. The
	// other 16 rules must still be withdrawn when the last route disappears.
	add(edges, "Edge", "", "conflict", object{
		"spec":   object{"members": []any{object{"machine": "node-1"}}},
		"status": object{"members": []any{observation("node-1", "192.0.2.1")}},
	})
	add(gateways, "Gateway", ns, "conflict", object{"spec": object{"gatewayClassName": "other"}})
	// The conflicting Gateway makes the port set uncertain, but the
	// configured source policy must still apply to every serving machine.
	r.firewallSources = []any{"10.0.0.0/8"}
	run()
	for _, name := range []string{"ingress-node-1", "ingress-node-2"} {
		rule, err := c.Resource(firewallRules).Get(ctx, name, meta.GetOptions{})
		check(t, err)
		sources, _, _ := u.NestedSlice(rule.Object, "spec", "sources")
		if !reflect.DeepEqual(sources, r.firewallSources) {
			t.Fatalf("%s retained stale sources %v", name, sources)
		}
	}
	check(t, c.Resource(routes).Namespace("apps").Delete(ctx, "fast", meta.DeleteOptions{}))
	r.firewallSources = []any{"10.68.0.0/16"}
	run()
	verifyRules(map[string][]any{"node-1": both})

	// Once the conflicting Edge no longer targets node-1, the last rule
	// can be removed even though the Gateway conflict persists.
	conflict, err := c.Resource(edges).Get(ctx, "conflict", meta.GetOptions{})
	check(t, err)
	conflict.Object["spec"] = object{"members": []any{object{"machine": "other"}}}
	conflict.Object["status"] = object{"members": []any{observation("other", "192.0.2.99")}}
	_, err = c.Resource(edges).Update(ctx, conflict, meta.UpdateOptions{})
	check(t, err)
	run()
	verifyRules(nil)
}

func observation(node, ip string) object {
	return object{"machine": node, "address": ip, "reason": "Resolved", "observedGeneration": int64(0), "observedAt": time.Now().UTC().Format(time.RFC3339Nano)}
}

func TestOnlyFreshDeclaredAddresses(t *testing.T) {
	now := time.Now()
	edge := &u.Unstructured{Object: object{"spec": object{"members": []any{object{"machine": "node"}}}}}
	valid := observation("node", "192.0.2.1")
	valid["observedAt"] = now.Format(time.RFC3339Nano)
	for _, tc := range []struct {
		key   string
		value any
	}{
		{"machine", "removed"}, {"observedGeneration", int64(1)}, {"reason", "Ambiguous"},
		{"observedAt", now.Add(-90 * time.Second).Format(time.RFC3339Nano)},
		{"address", "0.0.0.0"},
	} {
		invalid := runtime.DeepCopyJSON(valid)
		invalid[tc.key] = tc.value
		edge.Object["status"] = object{"members": []any{invalid, valid}}
		if got := addresses(edge, now); len(got) != 1 || got[0].ip != "192.0.2.1" {
			t.Fatalf("accepted %s=%v: %v", tc.key, tc.value, got)
		}
	}
}

// Exercise the actual periodic runner without delivering any watch events.
func TestRecoveryWithoutWatchEvents(t *testing.T) {
	c := client()
	var installed atomic.Bool
	first := make(chan struct{}, 1)
	recovered := make(chan struct{}, 1)
	c.PrependReactor("list", "edges", func(a kt.Action) (bool, runtime.Object, error) {
		if installed.Load() {
			select {
			case recovered <- struct{}{}:
			default:
			}
			return false, nil, nil
		}
		select {
		case first <- struct{}{}:
		default:
		}
		return true, nil, apierrors.NewNotFound(edges.GroupResource(), "")
	})
	r := &reconciler{client: c, cache: cache.NewSnapshotCache(false, cache.IDHash{}, nil)}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- (controller.Config{Interval: 10 * time.Millisecond, Timeout: time.Second}).Run(ctx, r, c)
	}()
	select {
	case <-first:
	case <-ctx.Done():
		t.Fatal("no initial discovery")
	}
	installed.Store(true)
	select {
	case <-recovered:
	case <-ctx.Done():
		t.Fatal("did not retry Edge discovery")
	}
	cancel()
	if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestLocalServiceAndPathOrder(t *testing.T) {
	c := client()
	r := reconciler{client: c}
	ctx := t.Context()
	svc := &u.Unstructured{Object: object{"apiVersion": "v1", "kind": "Service", "metadata": object{"name": "web", "namespace": "apps"},
		"spec": object{"internalTrafficPolicy": "Local", "ports": []any{object{"name": "web", "port": int64(80), "protocol": "TCP"}}}}}
	_, err := c.Resource(services).Namespace("apps").Create(ctx, svc, meta.CreateOptions{})
	check(t, err)
	slice := &u.Unstructured{Object: object{"apiVersion": "discovery.k8s.io/v1", "kind": "EndpointSlice", "metadata": object{"name": "web", "namespace": "apps", "labels": object{"kubernetes.io/service-name": "web"}},
		"ports": []any{object{"name": "web", "port": int64(8080)}}, "endpoints": []any{
			object{"nodeName": "storage", "addresses": []any{"10.0.0.1"}},
			object{"nodeName": "storage", "addresses": []any{"10.0.0.2"}, "conditions": object{"ready": false}},
		}}}
	_, err = c.Resource(endpoints).Namespace("apps").Create(ctx, slice, meta.CreateOptions{})
	check(t, err)
	var route gw.HTTPRoute
	check(t, convert.FromUnstructured(object{"metadata": object{"namespace": "apps"}, "spec": object{"rules": []any{object{
		"matches":     []any{object{}, object{"path": object{"type": "PathPrefix", "value": "/api/"}}, object{"path": object{"type": "Exact", "value": "/api"}}},
		"backendRefs": []any{object{"name": "web", "port": int64(80)}}}}}}, &route))
	if !supported(&route) {
		t.Fatal("expected supported route")
	}
	rules, err := r.newPass(ctx).rules(&route)
	check(t, err)
	if len(rules) != 3 || !rules[0].exact || rules[1].path != "/api" || rules[2].path != "/" {
		t.Fatal(rules)
	}
	b := rules[0].backends[0]
	if len(b.targets) != 0 || len(b.local["storage"]) != 1 || len(b.local["vps"]) != 0 {
		t.Fatal(b)
	}
	mixed := route.Spec.Rules[0].DeepCopy()
	mixed.Matches = []gw.HTTPRouteMatch{{}}
	missing := mixed.BackendRefs[0]
	missing.Name = "missing"
	good, bad := int32(80), int32(20)
	mixed.BackendRefs[0].Weight = &good
	missing.Weight = &bad
	mixed.BackendRefs = append(mixed.BackendRefs, missing)
	route.Spec.Rules = []gw.HTTPRouteRule{*mixed, route.Spec.Rules[0]}
	rules, err = r.newPass(ctx).rules(&route)
	if err == nil || len(rules) != 4 || rules[0].backends[0].name != b.name {
		t.Fatal("lost healthy paths", rules, err)
	}
	if m := rules[2]; len(m.backends) != 2 || m.backends[0].name != b.name || m.backends[1].name != invalidBackend || m.weights[0] != 80 || m.weights[1] != 20 {
		t.Fatal(m)
	}
	route.Spec.Rules[0].Matches[0].Headers = []gw.HTTPHeaderMatch{{Name: "X-Test", Value: "yes", Type: ptr.To(gw.HeaderMatchType("Unknown"))}}
	if supported(&route) {
		t.Fatal("unsupported match must not broaden routing")
	}
}
