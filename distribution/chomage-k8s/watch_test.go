package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/kubernetes"
	"github.com/theking90000/chomage/runner"
)

type observation func(context.Context) (base.Result, error)

func (f observation) Reconcile(ctx context.Context) (base.Result, error) { return f(ctx) }

func TestManagedReleaseWakesBootstrap(t *testing.T) {
	testManagedEvent(t, "/apis/helm.toolkit.fluxcd.io/v2/namespaces/chomage-system/helmreleases",
		`{"type":"MODIFIED","object":{"apiVersion":"helm.toolkit.fluxcd.io/v2","kind":"HelmRelease","metadata":{"name":"example"},"status":{"observedGeneration":1}}}`)
}

func TestAnnotatedSecretWakesBootstrap(t *testing.T) {
	testManagedEvent(t, "/api/v1/secrets",
		`{"type":"ADDED","object":{"apiVersion":"v1","kind":"Secret","metadata":{"uid":"example","annotations":{"credentials.chomage.dev/token":"example"}}}}`)
}

func testManagedEvent(t *testing.T, path, event string) {
	t.Helper()
	closed := make(chan struct{})
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("watch") != "true" {
			t.Errorf("unexpected request %s", r.URL)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		if r.URL.Path == path {
			defer close(closed)
			fmt.Fprintln(w, event)
		}
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer api.Close()
	config := fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: target
  cluster:
    server: %s
contexts:
- name: test
  context:
    cluster: target
current-context: test
`, api.URL)
	ctx, cancel := context.WithTimeout(kubernetes.WithKubeconfig(t.Context(), []byte(config)), 5*time.Second)
	defer cancel()
	calls := 0
	target := &watchedTarget{changes: make(chan struct{}, 1), child: observation(func(context.Context) (base.Result, error) {
		calls++
		if calls == 1 {
			return base.Result{State: base.Unknown}, nil
		}
		return base.Result{State: base.Converged}, nil
	})}
	defer target.stop()
	root := observation(func(ctx context.Context) (base.Result, error) {
		target.stop()
		return target.Reconcile(ctx)
	})
	got, err := runner.RunUntilSettledWithWakeup(ctx, root, time.Hour, target.changes)
	if err != nil || got.State != base.Converged || calls != 2 {
		t.Fatalf("got %+v after %d calls, error %v", got, calls, err)
	}
	select {
	case <-closed:
	case <-ctx.Done():
		t.Fatal("watch still open after retry")
	}
}
