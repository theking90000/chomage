package main

import (
	"k8s.io/utils/ptr"
	gw "sigs.k8s.io/gateway-api/apis/v1"
	"testing"
)

func exactConditions() gw.HTTPRouteMatch {
	return gw.HTTPRouteMatch{Method: ptr.To(gw.HTTPMethodGet),
		Headers:     []gw.HTTPHeaderMatch{{Name: "x-test", Value: "yes"}, {Name: "X-Test", Value: "ignored"}},
		QueryParams: []gw.HTTPQueryParamMatch{{Name: "mode", Value: "v2"}, {Name: "mode", Value: "ignored"}}}
}

func TestRejectConnect(t *testing.T) {
	var route gw.HTTPRoute
	route.Spec.Rules = []gw.HTTPRouteRule{{
		Filters: []gw.HTTPRouteFilter{{Type: gw.HTTPRouteFilterRequestRedirect, RequestRedirect: &gw.HTTPRequestRedirectFilter{}}},
		Matches: []gw.HTTPRouteMatch{{Method: ptr.To(gw.HTTPMethodConnect)}},
	}}
	if supported(&route) {
		t.Fatal("CONNECT requires a dedicated Envoy matcher and tunnel configuration")
	}
}

func TestMatchPrecedence(t *testing.T) {
	m := exactConditions()
	var route gw.HTTPRoute
	route.Spec.Rules = []gw.HTTPRouteRule{{
		Filters: []gw.HTTPRouteFilter{{Type: gw.HTTPRouteFilterRequestRedirect, RequestRedirect: &gw.HTTPRequestRedirectFilter{}}},
		Matches: []gw.HTTPRouteMatch{{}, {QueryParams: m.QueryParams}, {Headers: m.Headers}, {Method: m.Method}, m, {Path: &gw.HTTPPathMatch{Value: ptr.To("/long")}}},
	}}
	if !supported(&route) {
		t.Fatal("match rejected")
	}
	rules, err := (&reconciler{}).newPass(t.Context()).rules(&route)
	check(t, err)
	if len(rules) != 6 || rules[0].path != "/long" || !rules[1].method || len(rules[1].headers) != 2 || len(rules[1].query) != 1 || !rules[2].method || len(rules[3].headers) != 1 || len(rules[4].query) != 1 {
		t.Fatal(rules)
	}
	if rules[1].headers[1]["string_match"].(object)["exact"] != "yes" || rules[1].query[0]["string_match"].(object)["exact"] != "v2" {
		t.Fatal(rules[1])
	}
}

func regexConditions() gw.HTTPRouteMatch {
	return gw.HTTPRouteMatch{
		Path:        &gw.HTTPPathMatch{Type: ptr.To(gw.PathMatchRegularExpression), Value: ptr.To("/items/[0-9]+")},
		Headers:     []gw.HTTPHeaderMatch{{Name: "X-Test", Type: ptr.To(gw.HeaderMatchRegularExpression), Value: "ye[sS]"}},
		QueryParams: []gw.HTTPQueryParamMatch{{Name: "mode", Type: ptr.To(gw.QueryParamMatchRegularExpression), Value: "prod|dev"}},
	}
}

func TestRegexMatches(t *testing.T) {
	m := regexConditions()
	var route gw.HTTPRoute
	route.Spec.Rules = []gw.HTTPRouteRule{{
		Filters: []gw.HTTPRouteFilter{{Type: gw.HTTPRouteFilterRequestRedirect, RequestRedirect: &gw.HTTPRequestRedirectFilter{}}},
		Matches: []gw.HTTPRouteMatch{{}, m, {Path: &gw.HTTPPathMatch{Value: ptr.To("/items")}}, {Path: &gw.HTTPPathMatch{Type: ptr.To(gw.PathMatchExact), Value: ptr.To("/")}}},
	}}
	if !supported(&route) {
		t.Fatal("regex rejected")
	}
	rules, err := (&reconciler{}).newPass(t.Context()).rules(&route)
	check(t, err)
	if !rules[0].exact || rules[1].path != "/items" || !rules[2].regex || rules[3].path != "/" {
		t.Fatal(rules)
	}
	for _, field := range []*string{m.Path.Value, &m.Headers[0].Value, &m.QueryParams[0].Value} {
		old := *field
		for _, bad := range []string{"[", "(?=a)", "a{500}", "/[a-z]{96}", `/\p{L}+`, `/[a-zA-Z0-9_]{30}`, `/.{10}`} {
			*field = bad
			if supported(&route) {
				t.Errorf("accepted %q", bad)
			}
		}
		*field = old
	}
}
