package release

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
)

func TestUpstreamChart(t *testing.T) {
	const file = "http/upstream/http.yaml"
	const request = `["upstream/http.yaml"]`
	chart := chartMetadata{Name: "http", Version: "1.0.0", Annotations: map[string]string{UpstreamCRDs: request}}
	config, _ := json.Marshal(chart)
	build := func(names ...string) []byte {
		var layer bytes.Buffer
		gz := gzip.NewWriter(&layer)
		tw := tar.NewWriter(gz)
		for _, name := range names {
			data := []byte("example")
			if name == "http/Chart.yaml" {
				data = config
			}
			if err := tw.WriteHeader(&tar.Header{Name: name, Size: int64(len(data))}); err != nil {
				t.Fatal(err)
			}
			if _, err := tw.Write(data); err != nil {
				t.Fatal(err)
			}
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		return layer.Bytes()
	}
	layer := build("http/Chart.yaml", file, "http/crds/public.yaml")
	for _, names := range [][]string{{file}, {"http/Chart.yaml", file, file}, {"http/Chart.yaml", "http/x/../upstream/http.yaml"}, {"http/Chart.yaml", "http/charts/web/upstream/http.yaml"}} {
		if _, err := upstreamFiles(chart, request, build(names...)); err == nil {
			t.Fatalf("accepted %v", names)
		}
	}
	for _, paths := range []string{`[]`, `["crds/public.yaml"]`, `["upstream/http.yaml","upstream/http.yaml"]`} {
		if _, err := upstreamFiles(chart, paths, layer); err == nil {
			t.Fatalf("accepted %s", paths)
		}
	}
	const base = "/v2/test/http/"
	sum := func(data []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(data)) }
	manifest := []byte(fmt.Sprintf(`{"schemaVersion":2,"config":{"digest":%q,"size":%d,"mediaType":"application/vnd.cncf.helm.config.v1+json"},"layers":[{"digest":%q,"size":%d,"mediaType":"application/vnd.cncf.helm.chart.content.v1.tar+gzip"}]}`, sum(config), len(config), sum(layer), len(layer)))
	registry := http.NewServeMux()
	registry.HandleFunc(base+"manifests/"+sum(manifest), func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
		w.Header().Set("Docker-Content-Digest", sum(manifest))
		w.Write(manifest)
	})
	registry.HandleFunc(base+"blobs/"+sum(config), func(w http.ResponseWriter, _ *http.Request) { w.Write(config) })
	other := bytes.Clone(layer)
	other[4] ^= 1 // change gzip mtime without changing payload or descriptor size
	var tamper atomic.Bool
	registry.HandleFunc(base+"blobs/"+sum(layer), func(w http.ResponseWriter, _ *http.Request) {
		if tamper.Load() {
			w.Write(other)
			return
		}
		w.Write(layer)
	})
	server := httptest.NewTLSServer(registry)
	defer server.Close()
	r := coreapi.Registry{Repository: strings.TrimPrefix(server.URL, "https://") + "/test"}
	pin := coreapi.Application{Namespace: "isolated", Package: coreapi.Package{Registry: "example", Name: "http"}, Digest: sum(manifest), Version: chart.Version}
	_, files, err := chartRequests(t.Context(), r, pin, nil, server.Client().Transport)
	if err != nil || len(files) != 1 || string(files[0]) != "example" {
		t.Fatalf("failed to retrieve one pinned file: %v", err)
	}
	tamper.Store(true)
	if _, _, err := chartRequests(t.Context(), r, pin, nil, server.Client().Transport); err == nil {
		t.Fatal("accepted altered content")
	}
}
