package release

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/theking90000/chomage/applications/core/api"
)

func TestCandidates(t *testing.T) {
	tags := []string{"latest", "2", "2.1", "v5.0.0", "9.0.0-rc.2", "3.4.5+build", "03.0.0", "1.9.9", "1.10.0", "1.9.9", "100.0.0"}
	var got []string
	for _, v := range candidates(tags) {
		got = append(got, v.String())
	}
	if !slices.Equal(got, []string{"100.0.0", "1.10.0", "1.9.9"}) {
		t.Fatal(got)
	}
}

func TestDiscoveryFailures(t *testing.T) {
	token := rand.Text()
	for _, test := range []string{"denied", "missing", "timeout", "cancelled", "empty", "partial", "bad digest", "mismatch", "untrusted realm"} {
		t.Run(test, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			const prefix = "/v2/example/releases/chomage/"
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case prefix + "tags/list":
					switch test {
					case "denied":
						http.Error(w, token, http.StatusForbidden)
						return
					case "missing":
						http.NotFound(w, r)
						return
					case "timeout":
						<-r.Context().Done()
						return
					case "cancelled":
						cancel()
						return
					case "empty":
						w.Write([]byte(`{"tags":["latest"]}`))
						return
					case "partial":
						if r.URL.RawQuery != "" {
							http.Error(w, token, http.StatusUnauthorized)
							return
						}
						w.Header().Set("Link", `<`+prefix+`tags/list?last=1.0.0>; rel="next"`)
					case "untrusted realm":
						w.Header().Set("WWW-Authenticate", `Bearer realm="https://other.invalid/token"`)
						w.WriteHeader(http.StatusUnauthorized)
						return
					}
					w.Write([]byte(`{"tags":["2.0.0","1.0.0"]}`))
				case prefix + "manifests/2.0.0":
					if test != "bad digest" && test != "mismatch" {
						t.Error("resolved a partial listing")
					}
					digest := "sha256:" + strings.Repeat("a", 64)
					if test == "bad digest" {
						digest = "sha256:invalid"
					}
					w.Header().Set("Docker-Content-Digest", digest)
					w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
					w.Header().Set("Content-Length", "2")
				case prefix + "manifests/sha256:" + strings.Repeat("a", 64):
					w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
					w.Write([]byte("{}"))
				default:
					t.Error("unexpected request or fallback to older release")
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			registry := coreapi.Registry{Repository: strings.TrimPrefix(server.URL, "https://") + "/example"}
			app, err := discover(ctx, registry, coreapi.Package{Registry: "packages", Name: "releases/chomage"}, "reader", []byte(token), server.Client().Transport)
			if err == nil || app.Digest != "" || strings.Contains(err.Error(), token) {
				t.Fatal("expected a safe error without a pin")
			}
			if test == "timeout" && !errors.Is(err, context.DeadlineExceeded) || test == "cancelled" && !errors.Is(err, context.Canceled) {
				t.Fatal("lost context error")
			}
			if test == "mismatch" && !strings.Contains(err.Error(), "digest mismatch") {
				t.Fatal(err)
			}
			if test == "empty" && !strings.Contains(err.Error(), "no compatible") {
				t.Fatal(err)
			}
		})
	}
}

func TestBearerPullScope(t *testing.T) {
	password, token := rand.Text(), rand.Text()
	const scope = "repository:team/releases/chomage:pull"
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/team/releases/chomage/tags/list":
			if r.Header.Get("Authorization") != "Bearer "+token {
				w.Header().Set("WWW-Authenticate", `Bearer realm="https://`+r.Host+`/token",service="registry",scope="`+scope+`"`)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Write([]byte(`{"tags":[]}`))
		case "/token":
			user, pass, ok := r.BasicAuth()
			if !ok || user != "reader" || pass != password || !slices.Equal(r.URL.Query()["scope"], []string{scope}) {
				t.Error("expected a host-scoped pull login")
			}
			w.Write([]byte(`{"token":"` + token + `"}`))
		default:
			t.Error("unexpected registry path")
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	registry := coreapi.Registry{Repository: strings.TrimPrefix(server.URL, "https://") + "/team"}
	_, err := discover(t.Context(), registry, coreapi.Package{Registry: "packages", Name: "releases/chomage"}, "reader", []byte(password), server.Client().Transport)
	if err == nil || !strings.Contains(err.Error(), "no compatible") {
		t.Fatal("failed to read authenticated listing")
	}
}

// The reflector owns tag selection. Only serve manifest digests and the
// Helm config, so any attempt to list tags or pull content fails.
func TestSelectedMetadata(t *testing.T) {
	const base = "/v2/example/packages/news/"
	const config = `{"name":"news","version":"1.1.1","annotations":{"chomage.dev/runtime-rules":"[]"}}`
	configDigest := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(config)))
	layer := "sha256:" + strings.Repeat("a", 64)
	registry := http.NewServeMux()
	registry.HandleFunc(base+"blobs/"+configDigest, func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(config))
	})
	publish := func(kind, annotation string) string {
		manifest := fmt.Sprintf(`{"schemaVersion":2,"annotations":{"org.opencontainers.image.version":%q},"config":{"digest":%q,"size":%d,"mediaType":"application/vnd.cncf.%s.config.v1+json"},"layers":[{"digest":%q,"size":1024,"mediaType":"application/vnd.cncf.%s.content.v1.tar+gzip"}]}`, annotation, configDigest, len(config), kind, layer, map[string]string{"helm": "helm.chart", "flux": "flux"}[kind])
		digest := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(manifest)))
		registry.HandleFunc(base+"manifests/"+digest, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
			w.Header().Set("Docker-Content-Digest", digest)
			w.Write([]byte(manifest))
		})
		return digest
	}
	chart := publish("helm", "ignored")
	bundle := publish("flux", "2.0.0")
	unversioned := publish("flux", "")
	server := httptest.NewTLSServer(registry)
	defer server.Close()
	r := coreapi.Registry{Repository: strings.TrimPrefix(server.URL, "https://") + "/example"}
	pin := coreapi.Application{Namespace: "isolated", Package: coreapi.Package{Registry: "example", Name: "packages/news"}, Digest: chart, Version: "1.1.1"}
	annotations, files, err := chartRequests(t.Context(), r, pin, nil, server.Client().Transport)
	if err != nil || len(files) != 0 || annotations["chomage.dev/runtime-rules"] != "[]" {
		t.Fatalf("read chart requests from verified config: %v", err)
	}
	pin.Version = "1.1.2"
	if _, _, err := chartRequests(t.Context(), r, pin, nil, server.Client().Transport); err == nil {
		t.Fatal("accepted a different release version")
	}
	for _, tc := range []struct {
		digest   string
		platform bool
		want     string
	}{
		{chart, false, "1.1.1"},
		{bundle, true, "2.0.0"},
		{bundle, false, ""},
		{chart, true, ""},
		{unversioned, true, ""},
	} {
		pin := coreapi.Application{Package: coreapi.Package{Registry: "example", Name: "packages/news"}, Digest: tc.digest}
		version, err := metadata(t.Context(), r, pin, tc.platform, "", nil, server.Client().Transport)
		if version != tc.want || tc.want == "" && !errors.Is(err, ErrIncompatible) || tc.want != "" && err != nil {
			t.Errorf("metadata for %+v: %q, %v", tc, version, err)
		}
	}
}
