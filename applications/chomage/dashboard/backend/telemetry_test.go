package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type syntheticAPI struct {
	t       *testing.T
	replies map[string]string
}

func (s syntheticAPI) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != "GET" || req.URL.Scheme != "https" || req.URL.Host != "kubernetes.default.svc" ||
		req.Header.Get("Authorization") != "Bearer synthetic-only" || req.Header.Get("Accept") != "application/json" {
		s.t.Error("unexpected API request")
	}
	body, ok := s.replies[req.URL.RequestURI()]
	if !ok {
		s.t.Errorf("unapproved API path %s", req.URL.RequestURI())
	}
	result := &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
	switch body {
	case "denied":
		result.StatusCode = 403
	case "missing":
		result.StatusCode = 404
	case "redirect":
		result.StatusCode = 302
		result.Header.Set("Location", "https://elsewhere.invalid/secret")
	case "offline":
		return nil, fmt.Errorf("synthetic outage")
	}
	return result, nil
}

func fakeClient(t *testing.T, api map[string]string) kubeReader {
	return kubeReader{&http.Client{Transport: syntheticAPI{t, api}, CheckRedirect: noRedirect}, "synthetic-only"}
}

const (
	sourcePath = "/apis/source.toolkit.fluxcd.io/v1/namespaces/sync/gitrepositories/chomage"
	syncPath   = "/apis/kustomize.toolkit.fluxcd.io/v1/namespaces/sync/kustomizations/chomage"
	appPath    = "/apis/chomage.dev/v1/namespaces/apps/applications/welcome"
	widgetPath = "/apis/chomage.dev/v1/namespaces/apps/applications/widget"
)

func replies() map[string]string {
	return map[string]string{
		sourcePath: `{"apiVersion":"source.toolkit.fluxcd.io/v1","kind":"GitRepository","metadata":{"name":"chomage","namespace":"sync","generation":2,"uid":"source-id"},
 "spec":{"url":"` + sampleRepo + `","ref":{"branch":"main"}},
 "status":{"artifact":{"revision":"main@sha1:` + strings.Repeat("a", 40) + `"},"observedGeneration":2,
 "conditions":[{"type":"Ready","status":"True","observedGeneration":2}]}}`,
		syncPath: `{"apiVersion":"kustomize.toolkit.fluxcd.io/v1","kind":"Kustomization","metadata":{"name":"chomage","namespace":"sync","generation":3,"uid":"sync-id"},
 "spec":{"sourceRef":{"name":"chomage","kind":"GitRepository"},"targetNamespace":"apps"},
 "status":{"lastAppliedRevision":"main@sha1:` + strings.Repeat("a", 40) + `","observedGeneration":3,
 "conditions":[{"type":"Ready","status":"True","observedGeneration":3}]}}`,
		appPath: `{"apiVersion":"chomage.dev/v1","kind":"Application","metadata":{"name":"welcome","namespace":"apps","generation":2,
 "uid":"11223344-5566-7788-9900-aabbccddeeff","labels":{"kustomize.toolkit.fluxcd.io/name":"chomage","kustomize.toolkit.fluxcd.io/namespace":"sync"}},
 "spec":{"package":{"registry":"packages","name":"http"},"version":"1.0.0","values":{"machine":"beacon","message":"Example"}},
 "status":{"observedGeneration":2,"conditions":[{"type":"Ready","status":"True","observedGeneration":2,"reason":"ReleaseReady","message":"` + hidden + `"}]}}`,
		widgetPath: "denied",
	}
}

func observedState(t *testing.T, api map[string]string) stateView {
	t.Helper()
	snapshot, err := readSnapshot(sample(t))
	if err != nil {
		t.Fatal(err)
	}
	state := snapshot.view(strings.Repeat("a", 40), "", false)
	k := fakeClient(t, api)
	scope, live, err := k.binding(t.Context(), "sync/chomage")
	if err != nil {
		t.Fatal(err)
	}
	state.GitOps = live
	k.applications(t.Context(), state.Applications, scope, snapshot.config.Applications)
	body, _ := json.Marshal(state)
	if strings.Contains(string(body), hidden) || strings.Contains(string(body), "synthetic-only") {
		t.Fatal("telemetry returned raw values")
	}
	return state
}

func TestIndependentFluxAndApplicationObservations(t *testing.T) {
	api := replies()
	v := observedState(t, api)
	g := v.GitOps
	if g.Desired != v.Revision || g.Applied != v.Revision || g.Ready == nil || !*g.Ready || g.ObservedAt == "" ||
		g.Repository != sampleRepo || g.Branch != "main" || g.Sync != "sync" || g.Workload != "apps" {
		t.Fatal("Flux binding, revisions or health missing")
	}
	if v.ObservedAt != "" || v.Applications[1].ObservedAt != "" || v.Applications[0].State != "Ready" {
		t.Fatal("incorrect observation scope")
	}
	api[appPath] = strings.NewReplacer("ReleaseReady", "RegistryUnapproved", "True", "False").Replace(api[appPath])
	v = observedState(t, api)
	welcome := v.Applications[0]
	if v.GitOps.Ready == nil || !*v.GitOps.Ready || welcome.State != "Blocked" || welcome.Reason != "RegistryUnapproved" ||
		!strings.Contains(welcome.Message, "Registry/packages") || welcome.ObservedAt == "" {
		t.Fatal("a successful Flux sync hid an application blocker")
	}
}

func TestOptionalReadsRemainUnknownDuringOutages(t *testing.T) {
	for _, issue := range []string{"offline", "denied", "redirect", "malformed", "missing"} {
		t.Run(issue, func(t *testing.T) {
			api := replies()
			api[appPath] = issue
			v := observedState(t, api)
			if v.GitOps.Ready == nil || !*v.GitOps.Ready || v.Applications[0].ObservedAt != "" {
				t.Fatal("confused a missing application observation with Flux health")
			}
		})
	}
}

func TestMismatchedAndStaleObservations(t *testing.T) {
	for _, tc := range []struct{ path, from, to string }{
		{syncPath, `"observedGeneration":3`, `"observedGeneration":1`},
		{syncPath, strings.Repeat("a", 40), strings.Repeat("b", 40)},
		{syncPath, `"conditions":[`, `"conditions":[{"type":"Reconciling","status":"True","observedGeneration":3},`},
		{appPath, `"observedGeneration":2`, `"observedGeneration":1`},
		{appPath, `"namespace":"apps"`, `"namespace":"other"`},
		{appPath, `"chomage"`, `"another"`},
		{appPath, `"message":"Example"`, `"message":"old"`},
	} {
		api := replies()
		api[tc.path] = strings.Replace(api[tc.path], tc.from, tc.to, 1)
		v := observedState(t, api)
		if tc.path == syncPath && v.GitOps.Ready != nil || tc.path == appPath && v.Applications[0].State == "Ready" {
			t.Fatalf("trusted stale or mismatched %s in %s", tc.from, tc.path)
		}
	}
}
