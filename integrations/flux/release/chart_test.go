package release

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
)

func httpDefinition(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("../../../applications/http/chart/crds/httpmessages.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func httpChart(t *testing.T, entries ...string) []byte {
	t.Helper()
	var data bytes.Buffer
	gz := gzip.NewWriter(&data)
	tarball := tar.NewWriter(gz)
	for _, name := range append([]string{"http/Chart.yaml"}, entries...) {
		body := httpDefinition(t)
		h := tar.Header{Name: name, Typeflag: tar.TypeReg}
		switch name {
		case "http/Chart.yaml":
			body = "name: http\nversion: 1.0.0\n"
		case "http/templates/sample.yaml", "http/charts/other/crds/example.yaml":
			body = "ignored"
		case "http/crds/link.yaml":
			h.Typeflag, h.Linkname, body = tar.TypeSymlink, "message.yaml", ""
		}
		h.Size = int64(len(body))
		if err := tarball.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if _, err := tarball.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if tarball.Close() != nil || gz.Close() != nil {
		t.Fatal("cannot create chart")
	}
	return data.Bytes()
}

func TestChartAPI(t *testing.T) {
	const prefix = "/v2/acme/charts/http/"
	digest := func(b []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(b)) }
	layer := httpChart(t, "http/templates/sample.yaml", "http/charts/other/crds/example.yaml", "http/crds/message.yaml")
	config := []byte(`{"name":"http","version":"1.0.0"}`)
	manifest := []byte(fmt.Sprintf(`{"schemaVersion":2,"config":{"digest":%q,"size":%d,"mediaType":"application/vnd.cncf.helm.config.v1+json"},"layers":[{"digest":%q,"size":%d,"mediaType":"application/vnd.cncf.helm.chart.content.v1.tar+gzip"}]}`, digest(config), len(config), digest(layer), len(layer)))
	pin := digest(manifest)
	for _, test := range []string{"public", "private pinned", "wrong version", "corrupt layer", "wrong digest"} {
		t.Run(test, func(t *testing.T) {
			token := rand.Text()
			app := intent.Application{Package: intent.Package{Registry: "acme", Name: "charts/http"}, Version: "1.0.0"}
			if test != "public" {
				app.Digest = pin
			}
			if test == "wrong version" {
				app.Version = "2.0.0"
			}
			if test == "wrong digest" {
				app.Digest = digest(config)
			}
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if test == "private pinned" {
					if user, pass, _ := r.BasicAuth(); user != "reader" || pass != token {
						w.Header().Set("WWW-Authenticate", `Basic realm="charts"`)
						w.WriteHeader(http.StatusUnauthorized)
						return
					}
				} else if r.Header.Get("Authorization") != "" {
					t.Error("anonymous request contained credentials")
				}
				switch r.URL.Path {
				case prefix + "manifests/1.0.0", prefix + "manifests/" + pin, prefix + "manifests/" + digest(config):
					if strings.HasSuffix(r.URL.Path, "/1.0.0") && (app.Digest != "" || r.Method != http.MethodHead) {
						t.Error("followed tag instead of pin")
					}
					w.Header().Set("Docker-Content-Digest", pin)
					w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
					w.Write(manifest)
				case prefix + "blobs/" + digest(config):
					w.Write(config)
				case prefix + "blobs/" + digest(layer):
					if test == "corrupt layer" {
						body := slices.Clone(layer)
						body[0] ^= 1
						w.Write(body)
						return
					}
					w.Write(layer)
				default:
					t.Error("unexpected registry path")
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			r := intent.Registry{Repository: strings.TrimPrefix(server.URL, "https://") + "/acme"}
			if test == "private pinned" {
				r.Credential = "pull"
			}
			api, err := chartAPI(t.Context(), r, app, "reader", []byte(token), server.Client().Transport)
			if test == "public" || test == "private pinned" {
				if err != nil || api.Repository != r.Repository+"/charts/http" || api.Digest != pin ||
					!slices.Equal(api.Definitions, []string{httpDefinition(t)}) {
					t.Fatal("failed to import exact chart", err)
				}
			} else if err == nil || api.Digest != "" || strings.Contains(err.Error(), token) {
				t.Fatal("unverified chart or unsafe error")
			}
		})
	}
}

func TestChartArchive(t *testing.T) {
	const crd = "http/crds/message.yaml"
	chart := chartMetadata{Name: "http", Version: "1.0.0"}
	for _, paths := range [][]string{{}, {crd, crd}, {crd, "http/crds/link.yaml"}, {crd, "../chart.yaml"}, {crd, "http/crds/../other.yaml"}, {crd, "other/crds/x.yaml"}} {
		if _, err := chartDefinitions(chart, httpChart(t, paths...)); err == nil {
			t.Errorf("accepted chart entries %v", paths)
		}
	}
	chart.Version = "2.0.0"
	if _, err := chartDefinitions(chart, httpChart(t, crd)); err == nil {
		t.Fatal("accepted inconsistent Chart.yaml")
	}
}
