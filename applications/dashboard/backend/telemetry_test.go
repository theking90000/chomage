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
	sourcePath   = "/apis/source.toolkit.fluxcd.io/v1/namespaces/sync/gitrepositories/chomage"
	syncPath     = "/apis/kustomize.toolkit.fluxcd.io/v1/namespaces/sync/kustomizations/chomage"
	apps         = "/apis/apps/v1/namespaces/apps/"
	deployments  = apps + "deployments/welcome"
	daemonsets   = apps + "daemonsets/welcome"
	statefulsets = apps + "statefulsets/custom"
	releases     = "/apis/helm.toolkit.fluxcd.io/v2/namespaces/apps/helmreleases/widget"
)

func replies() map[string]string {
	data := map[string]string{
		"/apis/helm.toolkit.fluxcd.io/v2/namespaces/apps/helmreleases/welcome": "denied",
		sourcePath: `{"apiVersion":"source.toolkit.fluxcd.io/v1","kind":"GitRepository","metadata":{"name":"chomage","namespace":"sync","generation":2,"uid":"source-id"},
 "spec":{"url":"` + sampleRepo + `","ref":{"branch":"main"}},
 "status":{"artifact":{"revision":"main@sha1:` + strings.Repeat("a", 40) + `"},
 "conditions":[{"type":"Ready","status":"True","observedGeneration":2}]}}`,
		syncPath: `{"apiVersion":"kustomize.toolkit.fluxcd.io/v1","kind":"Kustomization","metadata":{"name":"chomage","namespace":"sync","generation":3,"uid":"sync-id"},
 "spec":{"sourceRef":{"name":"chomage","kind":"GitRepository"},"targetNamespace":"apps"},
 "status":{"lastAppliedRevision":"main@sha1:` + strings.Repeat("b", 40) + `",
 "conditions":[{"type":"Ready","status":"True","observedGeneration":3}]}}`,
		deployments: `{"kind":"Deployment","metadata":{"name":"welcome","namespace":"apps","generation":2},
 "spec":{"replicas":1,"private":"` + hidden + `"},
 "status":{"observedGeneration":2,"updatedReplicas":1,"readyReplicas":1,"availableReplicas":1}}`,
		statefulsets: `{"kind":"StatefulSet","metadata":{"name":"custom","namespace":"apps","generation":5},
 "spec":{"replicas":2},"status":{"observedGeneration":5,"updatedReplicas":2,"readyReplicas":1}}`,
		releases: `{"kind":"HelmRelease","metadata":{"name":"widget","namespace":"apps"},"spec":{"releaseName":"custom"}}`,
	}
	for _, kind := range []string{"deployments", "daemonsets", "statefulsets"} {
		for _, name := range []string{"welcome", "custom", "widget"} {
			path := apps + kind + "/" + name
			if data[path] == "" {
				data[path] = "missing"
			}
		}
	}
	return data
}

func observedState(t *testing.T, api map[string]string) stateView {
	t.Helper()
	snapshot, err := readSnapshot(sample(t))
	if err != nil {
		t.Fatal(err)
	}
	state := snapshot.view(strings.Repeat("c", 40), "", false)
	k := fakeClient(t, api)
	_, state.GitOps, err = k.binding(t.Context(), "sync/chomage")
	if err != nil {
		t.Fatal(err)
	}
	k.workloads(t.Context(), state.Applications, state.GitOps.Workload)
	body, _ := json.Marshal(state)
	if strings.Contains(string(body), hidden) || strings.Contains(string(body), "synthetic-only") {
		t.Fatal("telemetry returned raw values")
	}
	return state
}

func TestIndependentFluxAndWorkloadObservations(t *testing.T) {
	v := observedState(t, replies())
	g := v.GitOps
	if g.Desired != strings.Repeat("a", 40) || g.Applied != strings.Repeat("b", 40) || g.Ready == nil || !*g.Ready || g.ObservedAt == "" ||
		g.Repository != sampleRepo || g.Branch != "main" || g.Sync != "sync" || g.Workload != "apps" {
		t.Fatal("Flux binding, revisions or health missing")
	}
	if v.ObservedAt != "" {
		t.Fatal("fabricated a machine observation")
	}
	welcome, widget := v.Applications[0], v.Applications[1]
	if welcome.Ready == nil || !*welcome.Ready || widget.Ready == nil || *widget.Ready || widget.ObservedAt == "" {
		t.Fatal("controller status did not describe workload health")
	}
}

func TestOptionalReadsRemainUnknownDuringOutages(t *testing.T) {
	for _, issue := range []string{"offline", "denied", "redirect", "malformed"} {
		t.Run(issue, func(t *testing.T) {
			api := replies()
			api[deployments] = issue
			api[releases] = issue
			v := observedState(t, api)
			if v.GitOps.Ready == nil || !*v.GitOps.Ready {
				t.Fatal("optional read denied hid Flux binding")
			}
			for _, s := range v.Applications {
				if s.Ready != nil || s.ObservedAt != "" {
					t.Fatal("reported a missing application as observed")
				}
			}
		})
	}
	api := replies()
	api[releases] = "denied"
	v := observedState(t, api)
	if v.Applications[0].Ready == nil || !*v.Applications[0].Ready {
		t.Fatal("a denied optional read hid an independent observation")
	}
}

func TestMismatchedAndStaleObservations(t *testing.T) {
	api := replies()
	api[syncPath] = strings.Replace(api[syncPath], `"observedGeneration":3`, `"observedGeneration":1`, 1)
	api[deployments] = strings.Replace(api[deployments], `"observedGeneration":2`, `"observedGeneration":1`, 1)
	v := observedState(t, api)
	if v.GitOps.Ready != nil || v.Applications[0].Ready != nil {
		t.Fatal("trusted stale observations")
	}
	api = replies()
	api[sourcePath] = strings.Replace(api[sourcePath], "main@sha1:", "alternate@sha1:", 1)
	api[deployments] = strings.Replace(api[deployments], `"namespace":"apps"`, `"namespace":"other"`, 1)
	api[releases] = strings.Replace(api[releases], `"releaseName":`, `"targetNamespace":"other","releaseName":`, 1)
	v = observedState(t, api)
	if v.GitOps.Desired != "" || v.Applications[0].Ready != nil || v.Applications[1].Ready != nil {
		t.Fatal("accepted incorrect source or unrelated controllers")
	}
}

func TestDaemonSetAndMultipleControllers(t *testing.T) {
	api := replies()
	api[daemonsets] = `{"kind":"DaemonSet","metadata":{"name":"welcome","namespace":"apps","generation":7},
 "status":{"observedGeneration":7,"desiredNumberScheduled":3,"updatedNumberScheduled":3,"numberReady":2,"numberAvailable":2}}`
	v := observedState(t, api)
	if v.Applications[0].Ready == nil || *v.Applications[0].Ready {
		t.Fatal("one ready deployment hid an unready daemonset")
	}
}
