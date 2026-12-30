package main

import (
	"regexp"
	"testing"

	"k8s.io/utils/ptr"
	gw "sigs.k8s.io/gateway-api/apis/v1"
)

func TestPrefixReplacement(t *testing.T) {
	for _, tc := range []struct{ prefix, replacement, input, want string }{
		{"/foo", "/xyz/", "/foo/bar", "/xyz/bar"},
		{"/foo", "/xyz", "/foo", "/xyz"},
		{"/foo", "/xyz", "/foo/", "/xyz/"},
		{"/foo", "", "/foo", "/"},
		{"/foo", "/", "/foo/", "/"},
		{"/foo", "/", "/foo/bar", "/bar"},
		{"/", "/xyz", "/bar", "/xyz/bar"},
		{"/v1.0+", "/new", "/v1.0+/a", "/new/a"},
	} {
		action := object{}
		rewritePath(action, tc.prefix, &gw.HTTPPathModifier{Type: gw.PrefixMatchHTTPPathModifier, ReplacePrefixMatch: &tc.replacement})
		rw := action["regex_rewrite"].(object)
		pattern := regexp.MustCompile(rw["pattern"].(object)["regex"].(string))
		if got := pattern.ReplaceAllLiteralString(tc.input, rw["substitution"].(string)); got != tc.want {
			t.Errorf("%+v got %q", tc, got)
		}
	}
}

func TestRuleFilters(t *testing.T) {
	var route gw.HTTPRoute
	check(t, convert.FromUnstructured(object{"spec": object{"rules": []any{object{
		"matches": []any{object{"path": object{"type": "PathPrefix", "value": "/old/"}}},
		"filters": []any{object{"type": "RequestRedirect", "requestRedirect": object{"path": object{"type": "ReplacePrefixMatch", "replacePrefixMatch": "/new"}}}},
	}}}}, &route))
	if !supported(&route) {
		t.Fatal("redirect without backend rejected")
	}
	rules, err := (&reconciler{}).rules(t.Context(), &route)
	check(t, err)
	result := rules[0].route(site{host: "app.example.com"})
	if result["route"] != nil || result["redirect"].(object)["response_code"] != "FOUND" {
		t.Fatal(result)
	}
	spec := &route.Spec.Rules[0]
	redirect := spec.Filters[0]
	rewrite := gw.HTTPRouteFilter{Type: gw.HTTPRouteFilterURLRewrite, URLRewrite: &gw.HTTPURLRewriteFilter{Path: redirect.RequestRedirect.Path}}
	spec.Filters = append(spec.Filters, rewrite)
	if supported(&route) {
		t.Fatal("redirect with rewrite")
	}
	spec.Filters = []gw.HTTPRouteFilter{redirect}
	spec.BackendRefs = []gw.HTTPBackendRef{{}}
	spec.BackendRefs[0].Port = ptr.To(gw.PortNumber(80))
	if supported(&route) {
		t.Fatal("redirect with backend")
	}
	spec.Filters = []gw.HTTPRouteFilter{rewrite}
	if !supported(&route) {
		t.Fatal("valid rewrite rejected")
	}
	spec.Matches[0].Path.Type = ptr.To(gw.PathMatchExact)
	if supported(&route) {
		t.Fatal("prefix rewrite with exact path")
	}
	for _, filters := range [][]gw.HTTPRouteFilter{
		{{Type: gw.HTTPRouteFilterRequestMirror}},
		{{Type: gw.HTTPRouteFilterURLRewrite}},
		{{Type: gw.HTTPRouteFilterRequestHeaderModifier, RequestHeaderModifier: &gw.HTTPHeaderFilter{Remove: []string{"X-Test", "x-test"}}}},
		{{Type: gw.HTTPRouteFilterResponseHeaderModifier, ResponseHeaderModifier: &gw.HTTPHeaderFilter{Set: []gw.HTTPHeader{{Name: "X-Test", Value: "bad\r\nvalue"}}}}},
	} {
		spec.Filters = filters
		if supported(&route) {
			t.Errorf("accepted %+v", filters)
		}
	}
}

func TestRedirectPorts(t *testing.T) {
	s := site{host: "app.example.com", tls: true}
	d := &gw.HTTPRequestRedirectFilter{Scheme: ptr.To("http"), Port: ptr.To(gw.PortNumber(80))}
	a := s.redirectAction("/", d)
	if a["port_redirect"] != nil || a["scheme_redirect"] != "http" || a["host_redirect"] != s.host {
		t.Fatal(a)
	}
	s.host = "*.example.com"
	d.Scheme = nil
	d.Port = nil
	a = s.redirectAction("/", d)
	if a["host_redirect"] != nil || a["port_redirect"] != gw.PortNumber(443) {
		t.Fatal(a)
	}
}

func TestForwardingFilters(t *testing.T) {
	h := &gw.HTTPHeaderFilter{
		Set:    []gw.HTTPHeader{{Name: "X-Set", Value: "100%"}},
		Add:    []gw.HTTPHeader{{Name: "X-Add", Value: "extra"}},
		Remove: []string{"X-Delete"},
	}
	r := rule{path: "/", backends: []backend{{name: "web"}}, weights: []int32{1}, filters: []gw.HTTPRouteFilter{
		{Type: gw.HTTPRouteFilterRequestHeaderModifier, RequestHeaderModifier: h},
		{Type: gw.HTTPRouteFilterResponseHeaderModifier, ResponseHeaderModifier: h},
		{Type: gw.HTTPRouteFilterURLRewrite, URLRewrite: &gw.HTTPURLRewriteFilter{
			Hostname: ptr.To(gw.PreciseHostname("internal.example.com")),
			Path:     &gw.HTTPPathModifier{Type: gw.FullPathHTTPPathModifier, ReplaceFullPath: ptr.To("/index")},
		}},
	}}
	if !supportedFilters(gw.HTTPRouteRule{Filters: r.filters, BackendRefs: []gw.HTTPBackendRef{{}}}) {
		t.Fatal("valid filters rejected")
	}
	s := site{host: "app.example.com", rules: []rule{r}}
	_, err := (machine{"127.0.0.1": {s}}).snapshot("test")
	check(t, err)
	result := r.route(s)
	for _, direction := range []string{"request", "response"} {
		add := result[direction+"_headers_to_add"].([]object)
		if len(add) != 2 || add[0]["append_action"] != "OVERWRITE_IF_EXISTS_OR_ADD" || add[1]["append_action"] != "APPEND_IF_EXISTS_OR_ADD" ||
			add[0]["header"].(object)["value"] != "100%%" || result[direction+"_headers_to_remove"].([]string)[0] != "X-Delete" {
			t.Fatal(result)
		}
	}
	action := result["route"].(object)
	if action["host_rewrite_literal"] != gw.PreciseHostname("internal.example.com") || action["regex_rewrite"].(object)["substitution"] != "/index" {
		t.Fatal(action)
	}
}
