package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"filippo.io/age"

	"github.com/theking90000/chomage/packages/kubernetes"
	"github.com/theking90000/chomage/packages/resources"
)

func TestSecretScanWhileChartAndGitSyncStall(t *testing.T) {
	key, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	path := t.TempDir() + "/identity"
	if err := os.WriteFile(path, []byte(key.String()), 0600); err != nil {
		t.Fatal(err)
	}

	// Withhold every response until all three branches have reached the API.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	const crds = "/apis/apiextensions.k8s.io/v1/customresourcedefinitions/"
	var mu sync.Mutex
	waiting := map[string]bool{
		crds + "repositories.packages.chomage.dev": true,
		crds + "gitsyncs.git.chomage.dev":          true,
		"/api/v1/secrets":                          true,
	}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		delete(waiting, r.URL.Path)
		if len(waiting) == 0 {
			cancel()
		}
		mu.Unlock()
		<-ctx.Done()
	}))
	defer api.Close()
	config := []byte(`apiVersion: v1
kind: Config
clusters:
- name: pod
  cluster: {server: ` + api.URL + `}
contexts:
- name: pod
  context: {cluster: pod}
current-context: pod
`)
	run := kubernetes.WithKubeconfig(resources.WithKubeconfig(ctx, config), config)
	_, err = operator(path).Reconcile(run)
	mu.Lock()
	defer mu.Unlock()
	if err != context.Canceled || len(waiting) != 0 {
		t.Fatalf("outstanding requests %v, pass returned %v", waiting, err)
	}
}
