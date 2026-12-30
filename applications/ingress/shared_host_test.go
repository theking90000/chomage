package main

import (
	"encoding/base64"
	"fmt"
	"slices"
	"testing"

	cache "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/util/cert"
	gw "sigs.k8s.io/gateway-api/apis/v1"
)

func TestSharedHostnameLifecycle(t *testing.T) {
	ctx, c := t.Context(), client()
	r := reconciler{client: c, cache: cache.NewSnapshotCache(false, cache.IDHash{}, nil)}
	const host = "hooks.example.com"
	const ip = "192.0.2.1"
	create := func(g schema.GroupVersionResource, kind, namespace, name string, fields object) {
		t.Helper()
		item := &u.Unstructured{Object: fields}
		item.SetAPIVersion(g.GroupVersion().String())
		item.SetKind(kind)
		item.SetName(name)
		item.SetNamespace(namespace)
		_, err := c.Resource(g).Namespace(namespace).Create(ctx, item, meta.CreateOptions{})
		check(t, err)
	}
	run := func() { t.Helper(); _, err := r.Reconcile(ctx); check(t, err) }
	create(edges, "Edge", "", "public", object{"spec": object{"members": []any{object{"machine": "node"}}}, "status": object{"members": []any{observation("node", ip)}}})
	// Each namespace has a local Service with the same name.
	add := func(namespace, path, target string) {
		t.Helper()
		create(services, "Service", namespace, "receiver", object{"spec": object{"ports": []any{object{"port": int64(80), "protocol": "TCP"}}}})
		create(routes, "HTTPRoute", namespace, "hook", object{"spec": object{
			"parentRefs": []any{object{"namespace": ns, "name": "public"}},
			"hostnames":  []any{host},
			"rules": []any{object{
				"matches":     []any{object{"path": object{"type": "Exact", "value": path}}},
				"filters":     []any{object{"type": "URLRewrite", "urlRewrite": object{"path": object{"type": "ReplaceFullPath", "replaceFullPath": target}}}},
				"backendRefs": []any{object{"name": "receiver", "port": int64(80)}},
			}},
		}})
	}
	add("apps", "/prod", "/hook/a")
	add("flux-system", "/dev", "/hook/b")
	run()
	conditions := func(namespace string, wantRefs, wantShared string) {
		t.Helper()
		route, err := c.Resource(routes).Namespace(namespace).Get(ctx, "hook", meta.GetOptions{})
		check(t, err)
		parents, _, _ := u.NestedSlice(route.Object, "status", "parents")
		got := map[string]any{}
		for _, condition := range parents[0].(object)["conditions"].([]any) {
			v := condition.(object)
			got[v["type"].(string)] = v["status"]
		}
		if got["Accepted"] != "True" || got["ResolvedRefs"] != wantRefs || got["DNSReady"] != wantShared || got["TLSReady"] != wantShared {
			t.Fatalf("%s: %v", namespace, got)
		}
	}
	for _, namespace := range []string{"apps", "flux-system"} {
		conditions(namespace, "True", "False")
	}
	name := hostnameID(host)
	for g, reason := range map[schema.GroupVersionResource]string{bindings: "Published", certificates: "Ready"} {
		api := (&pass{reconciler: &r}).api(g)
		obj, err := api.Get(ctx, name, meta.GetOptions{})
		check(t, err)
		obj.Object["status"] = object{"reason": reason, "observedGeneration": obj.GetGeneration()}
		_, err = api.UpdateStatus(ctx, obj, meta.UpdateOptions{})
		check(t, err)
	}
	crt, key, err := cert.GenerateSelfSignedCertKey(host, nil, nil)
	check(t, err)
	create(secrets, "Secret", ns, name, object{"data": object{"tls.crt": base64.StdEncoding.EncodeToString(crt), "tls.key": base64.StdEncoding.EncodeToString(key)}})
	verify := func(want int, target string) {
		t.Helper()
		run()
		for _, g := range []schema.GroupVersionResource{bindings, certificates} {
			list, err := (&pass{reconciler: &r}).api(g).List(ctx, meta.ListOptions{})
			check(t, err)
			if len(list.Items) != min(1, want) {
				t.Fatalf("%s: %d requests", g.Resource, len(list.Items))
			}
		}
		gateway, err := c.Resource(gateways).Namespace(ns).Get(ctx, "public", meta.GetOptions{})
		check(t, err)
		listeners, _, _ := u.NestedSlice(gateway.Object, "spec", "listeners")
		sites := r.previous["node"][ip]
		if len(listeners) != 1+min(1, want) || len(sites) != min(1, want) {
			t.Fatalf("listeners=%d sites=%d", len(listeners), len(sites))
		}
		if want == 0 {
			return
		}
		s := sites[0]
		if s.host != host || s.secret == "" || len(s.rules) != want {
			t.Fatalf("host=%s secret=%s rules=%d", s.host, s.secret, len(s.rules))
		}
		if want == 2 {
			prod := s.rules[0]
			if prod.path != "/prod" || *prod.filters[0].URLRewrite.Path.ReplaceFullPath != target {
				t.Fatal(prod)
			}
		}
		dev := s.rules[want-1]
		if dev.path != "/dev" || dev.backends[0].name != "flux-system/receiver/80" || *dev.filters[0].URLRewrite.Path.ReplaceFullPath != "/hook/b" {
			t.Fatal(dev)
		}
	}
	verify(2, "/hook/a")
	conditions("apps", "True", "True")
	conditions("flux-system", "True", "True")
	c.ClearActions()
	run()
	for _, action := range c.Actions() {
		if action.GetVerb() != "get" && action.GetVerb() != "list" {
			t.Fatalf("unexpected %s on %s at convergence", action.GetVerb(), action.GetResource())
		}
	}
	// A later route cannot claim the same exact path with a different rewrite.
	add("other", "/prod", "/hook/c")
	verify(2, "/hook/a")
	duplicate, err := c.Resource(routes).Namespace("other").Get(ctx, "hook", meta.GetOptions{})
	check(t, err)
	checkRejected(t, duplicate, "MatchConflict")
	check(t, c.Resource(services).Namespace("apps").Delete(ctx, "receiver", meta.DeleteOptions{}))
	verify(2, "/hook/a")
	conditions("apps", "False", "True")
	conditions("flux-system", "True", "True")
	check(t, c.Resource(routes).Namespace("apps").Delete(ctx, "hook", meta.DeleteOptions{}))
	verify(2, "/hook/c")
	conditions("other", "True", "True")
	check(t, c.Resource(routes).Namespace("other").Delete(ctx, "hook", meta.DeleteOptions{}))
	verify(1, "")
	conditions("flux-system", "True", "True")
	check(t, c.Resource(routes).Namespace("flux-system").Delete(ctx, "hook", meta.DeleteOptions{}))
	verify(0, "")
}

func TestSharedMatchOrder(t *testing.T) {
	first := &attachment{rules: []rule{{path: "/api"}, {path: "/"}}}
	second := &attachment{rules: []rule{{exact: true, path: "/api"}, {path: "/api/v2"}, {path: "/api"}}}
	first.route.Annotations = map[string]string{"ingress.chomage.dev/https": "false", "ingress.chomage.dev/dns": "false"}
	second.route.Annotations = first.route.Annotations
	// A second hostname on the first route must retain its unmerged rules.
	first.rules = slices.Grow(first.rules, 4)
	first.rules[0].backends = []backend{{name: "first"}}
	second.rules[2].backends = []backend{{name: "second"}}
	s, err := (&pass{}).resolveHost("example.org", []*attachment{first, second})
	check(t, err)
	if first.rules[0].path != "/api" || first.rules[1].path != "/" {
		t.Fatal("merged rules leaked into another hostname")
	}
	if len(s.rules) != 4 || !s.rules[0].exact || s.rules[1].path != "/api/v2" || s.rules[2].backends[0].name != "first" || s.rules[3].path != "/" || !second.contributes {
		t.Fatal(s.rules)
	}
}

func TestSharedHostAdmission(t *testing.T) {
	route := func(edge string, hosts ...gw.Hostname) *attachment {
		a := &attachment{edge: edge, parent: object{}}
		a.route.Spec.Hostnames = hosts
		return a
	}
	const host = "shared.example.org"
	first := route("public", host)
	other := route("private", "free.example.org", host)
	dns := route("public", host)
	dns.route.Annotations = map[string]string{"ingress.chomage.dev/dns": "false"}
	http := route("public", host)
	http.route.Annotations = map[string]string{"ingress.chomage.dev/https": "false"}
	duplicate := route("public", host, host)
	all := []*attachment{first, other, dns, http, duplicate}
	for i := range 62 {
		all = append(all, route("public", gw.Hostname(fmt.Sprintf("app-%d.example.org", i))))
	}
	shared := route("public", host)
	shared.route.Annotations = map[string]string{"ingress.chomage.dev/dns": "true", "ingress.chomage.dev/https": "true"}
	extra := route("public", host, "extra.example.org")
	groups := groupHosts(append(all, shared, extra))
	for _, a := range []*attachment{other, dns, http, duplicate} {
		if a.rejected != "HostnameConflict" {
			t.Fatal(a.rejected)
		}
	}
	if len(groups) != 63 || len(groups[host]) != 2 || shared.rejected != "" || extra.rejected != "TooManyListeners" || groups["free.example.org"] != nil {
		t.Fatal("incorrect hostname or listener accounting")
	}
}

func checkRejected(t *testing.T, route *u.Unstructured, reason string) {
	t.Helper()
	parents, _, _ := u.NestedSlice(route.Object, "status", "parents")
	if len(parents) != 1 {
		t.Fatalf("expected one parent, got %v", parents)
	}
	for _, item := range parents[0].(object)["conditions"].([]any) {
		c := item.(object)
		if c["type"] == "Accepted" && c["status"] == "False" && c["reason"] == reason {
			return
		}
	}
	t.Fatalf("expected %s on %s, got %v", reason, route.GetName(), parents)
}

func TestGatewayReplacementPreservesClaim(t *testing.T) {
	c, ctx := client(), t.Context()
	const host = "review.example.org"
	api := c.Resource(routes).Namespace("apps")
	for _, edge := range []string{"a-private", "b-public"} {
		_, err := c.Resource(edges).Create(ctx, &u.Unstructured{Object: object{"apiVersion": "edge.chomage.dev/v1", "kind": "Edge", "metadata": object{"name": edge}}}, meta.CreateOptions{})
		check(t, err)
		_, err = api.Create(ctx, &u.Unstructured{Object: object{
			"apiVersion": group + "/v1", "kind": "HTTPRoute", "metadata": object{"name": edge, "namespace": "apps"},
			"spec": object{"parentRefs": []any{object{"name": edge, "namespace": ns}}, "hostnames": []any{host},
				"rules": []any{object{"backendRefs": []any{object{"name": "web", "port": int64(80)}}}}},
		}}, meta.CreateOptions{})
		check(t, err)
	}
	// Start with no in-memory state every time.
	run := func(want string) {
		t.Helper()
		r := reconciler{client: c, cache: cache.NewSnapshotCache(false, cache.IDHash{}, nil)}
		_, err := r.Reconcile(ctx)
		check(t, err)
		obj, err := c.Resource(bindings).Get(ctx, hostnameID(host), meta.GetOptions{})
		if want == "" {
			if !apierrors.IsNotFound(err) {
				t.Fatalf("expected old binding withdrawn, got %v", err)
			}
			return
		}
		check(t, err)
		if got, _, _ := u.NestedString(obj.Object, "spec", "edge"); got != want {
			t.Fatalf("DNSBinding points at %s, want %s", got, want)
		}
		if want == "a-private" {
			other, err := api.Get(ctx, "b-public", meta.GetOptions{})
			check(t, err)
			checkRejected(t, other, "HostnameConflict")
		}
	}
	run("a-private")
	gwAPI := c.Resource(gateways).Namespace(ns)
	terminate := func(edge string) {
		t.Helper()
		gateway, err := gwAPI.Get(ctx, edge, meta.GetOptions{})
		check(t, err)
		now := meta.Now()
		gateway.SetDeletionTimestamp(&now)
		_, err = gwAPI.Update(ctx, gateway, meta.UpdateOptions{})
		check(t, err)
	}
	terminate("a-private")
	run("a-private")
	first, err := api.Get(ctx, "a-private", meta.GetOptions{})
	check(t, err)
	checkRejected(t, first, "GatewayUnavailable")
	check(t, gwAPI.Delete(ctx, "a-private", meta.DeleteOptions{}))
	run("a-private")
	// A replacement on a different Edge must not keep the previous binding.
	terminate("b-public")
	check(t, api.Delete(ctx, "a-private", meta.DeleteOptions{}))
	run("")
	check(t, gwAPI.Delete(ctx, "b-public", meta.DeleteOptions{}))
	run("b-public")
}

func TestSharedMatchIdentity(t *testing.T) {
	get, post := gw.HTTPMethodGet, gw.HTTPMethodPost
	match := gw.HTTPRouteMatch{
		Method:      &get,
		Headers:     []gw.HTTPHeaderMatch{{Name: "X-ID", Value: "one"}, {Name: "X-Version", Value: "v1"}},
		QueryParams: []gw.HTTPQueryParamMatch{{Name: "q", Value: "a"}, {Name: "sort", Value: "b"}},
	}
	key := func(m gw.HTTPRouteMatch) string {
		t.Helper()
		r, ok := (rule{}).requestMatch(m)
		if !ok {
			t.Fatal("unexpected invalid match")
		}
		result, err := r.matchKey()
		check(t, err)
		return result
	}
	original := key(match)
	slices.Reverse(match.Headers)
	slices.Reverse(match.QueryParams)
	match.Headers[1].Name = "x-id"
	if key(match) != original {
		t.Fatal("header case or condition order changed identity")
	}
	match.Method = &post
	if key(match) == original {
		t.Fatal("different methods conflicted")
	}
	match.Method = &get
	match.Headers[0].Value = "v2"
	if key(match) == original {
		t.Fatal("different header values conflicted")
	}
	match.Headers[0].Value = "v1"
	match.QueryParams[0].Value = "c"
	if key(match) == original {
		t.Fatal("different query values conflicted")
	}
}
