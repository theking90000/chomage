package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const testDigest = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func testRegistry(t *testing.T) string {
	t.Helper()
	t.Setenv("DOCKER_CONFIG", t.TempDir())
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "HEAD" || r.URL.Path != "/v2/charts/remote-storage/manifests/main" && r.URL.Path != "/v2/charts/portable-storage/manifests/main" && r.URL.Path != "/v2/charts/storage/manifests/main" && r.URL.Path != "/v2/charts/backup/manifests/main" && r.URL.Path != "/v2/charts/backup-scheduler/manifests/main" && r.URL.Path != "/v2/charts/git-watch/manifests/main" && r.URL.Path != "/v2/charts/ingress/manifests/main" && r.URL.Path != "/v2/charts/metrics/manifests/main" && r.URL.Path != "/v2/charts/node-exporter/manifests/main" && r.URL.Path != "/v2/charts/kube-state-metrics/manifests/main" && r.URL.Path != "/v2/charts/metrics-server/manifests/main" && r.URL.Path != "/v2/charts/grafana/manifests/main" && r.URL.Path != "/v2/charts/sso/manifests/main" && r.URL.Path != "/v2/charts/certs/manifests/main" && r.URL.Path != "/v2/charts/dns/manifests/main" && r.URL.Path != "/v2/charts/edge/manifests/main" && r.URL.Path != "/v2/charts/auto-updater/manifests/main" && r.URL.Path != "/v2/charts/git-editor/manifests/main" && r.URL.Path != "/v2/charts/operator/manifests/main" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
		w.Header().Set("Content-Length", "512")
		w.Header().Set("Docker-Content-Digest", testDigest)
	}))
	t.Cleanup(server.Close)
	old := http.DefaultClient
	http.DefaultClient = server.Client()
	t.Cleanup(func() { http.DefaultClient = old })
	return "oci://" + strings.TrimPrefix(server.URL, "https://") + "/charts"
}

func TestMissingChartTag(t *testing.T) {
	if _, err := chartDigest(testRegistry(t), operatorChart, "missing"); err == nil {
		t.Fatal("resolved missing tag")
	}
}
