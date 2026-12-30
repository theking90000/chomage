package main

import (
	gw "sigs.k8s.io/gateway-api/apis/v1"
	"testing"
	"time"
)

func TestRouteTimeouts(t *testing.T) {
	for _, tc := range []struct {
		request, backend         gw.Duration
		wantRequest, wantBackend string
	}{
		{"", "", "0.000s", "0s"}, {"0s", "0s", "0.000s", "0s"}, {"1h2m3s4ms", "", "3723.004s", "0s"},
		{"", "125ms", "0.000s", "125ms"}, {"0s", "2s", "0.000s", "2s"}, {"5s", "0s", "5.000s", "0s"},
		{"5s", "2s", "5.000s", "2s"}, {"5s", "5s", "5.000s", "5s"}, {"1s", "2s", "", ""},
		{"-1s", "", "", ""}, {"", "1.5s", "", ""}, {"1us", "", "", ""},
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
		if supported(&route) != (tc.wantRequest != "") {
			t.Fatalf("unexpected validation %+v", tc)
		}
		if tc.wantRequest == "" {
			continue
		}
		r := &reconciler{client: client()}
		rules, _ := r.newPass(t.Context()).rules(&route)
		wantBackend, err := time.ParseDuration(tc.wantBackend)
		check(t, err)
		if rules[0].backendTimeout != wantBackend {
			t.Errorf("%+v got backend timeout %v", tc, rules[0].backendTimeout)
		}
		if got := rules[0].route(site{})["route"].(object)["timeout"]; got != tc.wantRequest {
			t.Errorf("%+v got %v", tc, got)
		}
	}
}
