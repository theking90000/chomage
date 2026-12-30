package main

import (
	gw "sigs.k8s.io/gateway-api/apis/v1"
	"testing"
)

func TestRouteTimeouts(t *testing.T) {
	for _, tc := range []struct {
		request, backend gw.Duration
		want             string
	}{
		{"", "", "0s"}, {"0s", "0s", "0s"}, {"1h2m3s4ms", "", "3723.004s"},
		{"", "125ms", "0.125s"}, {"0s", "2s", "2s"}, {"5s", "0s", "5s"},
		{"5s", "2s", "2s"}, {"5s", "5s", "5s"}, {"1s", "2s", ""},
		{"-1s", "", ""}, {"", "1.5s", ""}, {"1us", "", ""},
	} {
		var route gw.HTTPRoute
		check(t, convert.FromUnstructured(object{"spec": object{"rules": []any{object{
			"backendRefs": []any{object{"name": "web", "port": int64(80)}},
		}}}}, &route))
		timeouts := &gw.HTTPRouteTimeouts{}
		if tc.request != "" {
			timeouts.Request = &tc.request
		}
		if tc.backend != "" {
			timeouts.BackendRequest = &tc.backend
		}
		route.Spec.Rules[0].Timeouts = timeouts
		if supported(&route) != (tc.want != "") {
			t.Fatalf("unexpected validation %+v", tc)
		}
		if tc.want == "" {
			continue
		}
		r := &reconciler{client: client()}
		rules, _ := r.rules(t.Context(), &route)
		if got := rules[0].route(site{})["route"].(object)["timeout"]; got != tc.want {
			t.Errorf("%+v got %v", tc, got)
		}
	}
}
