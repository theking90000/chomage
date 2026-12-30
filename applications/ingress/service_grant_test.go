package main

import (
	"testing"

	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	gw "sigs.k8s.io/gateway-api/apis/v1"
)

func TestServiceReferenceGrants(t *testing.T) {
	ctx, c := t.Context(), client()
	controller := &reconciler{client: c}
	for _, namespace := range []string{"apps", "shared"} {
		svc := &u.Unstructured{Object: object{"apiVersion": "v1", "kind": "Service", "metadata": object{"namespace": namespace, "name": "api"},
			"spec": object{"ports": []any{object{"port": int64(80), "protocol": "TCP"}}}}}
		_, err := c.Resource(services).Namespace(namespace).Create(ctx, svc, meta.CreateOptions{})
		check(t, err)
	}
	slice := &u.Unstructured{Object: object{"apiVersion": "discovery.k8s.io/v1", "kind": "EndpointSlice",
		"metadata": object{"namespace": "shared", "name": "api", "labels": object{"kubernetes.io/service-name": "api"}},
		"ports":    []any{object{"port": int64(8080)}}, "endpoints": []any{object{"addresses": []any{"10.0.0.2"}}}}}
	_, err := c.Resource(endpoints).Namespace("shared").Create(ctx, slice, meta.CreateOptions{})
	check(t, err)
	var route gw.HTTPRoute
	check(t, convert.FromUnstructured(object{"metadata": object{"namespace": "apps", "annotations": object{"ingress.chomage.dev/https": "false", "ingress.chomage.dev/dns": "false"}},
		"spec": object{"hostnames": []any{"example.com"}, "rules": []any{object{"backendRefs": []any{
			object{"name": "api", "namespace": "shared", "port": int64(80), "weight": int64(20)},
			object{"name": "api", "port": int64(80), "weight": int64(80)},
		}}}}}, &route))
	if !supported(&route) {
		t.Fatal("cross-namespace reference rejected before authorization")
	}
	verify := func(allowed bool) {
		t.Helper()
		c.ClearActions()
		p := controller.newPass(ctx)
		a := attachment{route: route}
		sites, err := p.resolve(&a, map[string][]string{})
		check(t, err)
		r := sites[0].rules[0]
		if r.backends[1].name != "apps/api/80" || r.weights[0] != 20 || r.weights[1] != 80 {
			t.Fatal(r)
		}
		if allowed {
			if a.backendIssue != "" || r.backends[0].name != "shared/api/80" || len(r.backends[0].targets) != 1 {
				t.Fatal(a.backendIssue, r)
			}
			return
		}
		if a.backendIssue != "RefNotPermitted" || r.backends[0].name != invalidBackend {
			t.Fatal(a.backendIssue, r)
		}
		for _, act := range c.Actions() {
			if act.GetNamespace() == "shared" && act.GetResource() != grants {
				t.Fatalf("unauthorized read %v", act)
			}
		}
	}
	verify(false)
	api := c.Resource(grants).Namespace("shared")
	for _, tc := range []struct {
		source, kind, name string
		allowed            bool
	}{
		{"other", "HTTPRoute", "api", false}, {"apps", "Gateway", "api", false}, {"apps", "HTTPRoute", "other", false},
		{"apps", "HTTPRoute", "api", true}, {"apps", "HTTPRoute", "", true},
	} {
		to := object{"group": "", "kind": "Service"}
		if tc.name != "" {
			to["name"] = tc.name
		}
		grant := &u.Unstructured{Object: object{"apiVersion": group + "/v1", "kind": "ReferenceGrant", "metadata": object{"namespace": "shared", "name": "allow"},
			"spec": object{"from": []any{object{"group": group, "kind": tc.kind, "namespace": tc.source}}, "to": []any{to}}}}
		_, err := api.Create(ctx, grant, meta.CreateOptions{})
		check(t, err)
		verify(tc.allowed)
		check(t, api.Delete(ctx, "allow", meta.DeleteOptions{}))
		verify(false)
	}
}
