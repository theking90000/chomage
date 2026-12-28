package incluster

import (
	"bytes"
	"context"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/kubernetes"
	"github.com/theking90000/chomage/packages/resources"
)

type probe struct{ t *testing.T }

func (p probe) Reconcile(ctx context.Context) (base.Result, error) {
	config, err := resources.KubeconfigFromContext(ctx)
	if err != nil || bytes.Contains(config, []byte("test-token")) {
		p.t.Fatal("expected a file-backed kubeconfig")
	}
	inventory, err := resources.ClientFromContext(ctx)
	if err != nil {
		return base.Result{}, err
	}
	cluster, err := kubernetes.ClientFromContext(ctx)
	if err != nil {
		return base.Result{}, err
	}
	defer cluster.Close()
	for _, client := range []dynamic.Interface{inventory, cluster} {
		_, err := client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "namespaces"}).Get(ctx, "default", metav1.GetOptions{})
		if err != nil {
			return base.Result{}, err
		}
	}
	return base.Result{State: base.Pending}, nil
}

func TestPodClients(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/namespaces/default" || r.Header.Get("Authorization") != "Bearer test-token" {
			t.Error("unexpected request or ServiceAccount token")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"default"}}`))
	}))
	defer server.Close()
	dir := t.TempDir()
	cfg := &rest.Config{Host: server.URL, BearerTokenFile: dir + "/token"}
	cfg.CAFile = dir + "/ca.crt"
	if err := os.WriteFile(cfg.CAFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg.BearerTokenFile, []byte("test-token"), 0600); err != nil {
		t.Fatal(err)
	}
	result, err := (reconciler{probe{t}}).run(t.Context(), cfg)
	if err != nil || result.State != base.Pending {
		t.Fatalf("%+v: %v", result, err)
	}
}
