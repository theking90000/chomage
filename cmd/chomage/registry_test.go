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
	mux := http.NewServeMux()
	for chart := range integrations {
		mux.HandleFunc("HEAD /v2/charts/"+chart+"/manifests/main", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
			w.Header().Set("Content-Length", "512")
			w.Header().Set("Docker-Content-Digest", testDigest)
		})
	}
	server := httptest.NewTLSServer(mux)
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
