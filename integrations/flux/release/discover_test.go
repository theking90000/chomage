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
	"github.com/theking90000/chomage/applications/updater/api"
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

// Exercise the actual tag, manifest and config requests over TLS. Development
// tags point at a different digest for the same semantic release.
func TestChartSelection(t *testing.T) {
	const base = "/v2/example/charts/news/"
	registry := http.NewServeMux()
	registry.HandleFunc(base+"tags/list", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"tags":["1.1.0","1.1.1","1.9.0","2.0.0","3.0.0-rc.1","main"]}`))
	})
	publish := func(tag, version string) string {
		config := fmt.Sprintf(`{"version":%q,"description":%q}`, version, tag)
		configDigest := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(config)))
		manifest := fmt.Sprintf(`{"schemaVersion":2,"config":{"digest":%q,"size":%d,"mediaType":"application/vnd.cncf.helm.config.v1+json"},"layers":[{"digest":%q,"size":1024,"mediaType":"application/vnd.cncf.helm.chart.content.v1.tar+gzip"}]}`, configDigest, len(config), configDigest)
		digest := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(manifest)))
		respond := func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
			w.Header().Set("Docker-Content-Digest", digest)
			w.Write([]byte(manifest))
		}
		registry.HandleFunc(base+"manifests/"+tag, respond)
		registry.HandleFunc(base+"manifests/"+digest, respond)
		registry.HandleFunc(base+"blobs/"+configDigest, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(config)) })
		return digest
	}
	digests := map[string]string{}
	for _, v := range []string{"1.1.0", "1.1.1", "1.9.0", "2.0.0"} {
		digests[v] = publish(v, v)
	}
	dev := publish("main", "1.1.0")
	server := httptest.NewTLSServer(registry)
	defer server.Close()
	r := coreapi.Registry{Repository: strings.TrimPrefix(server.URL, "https://") + "/example"}
	app := coreapi.Application{Package: coreapi.Package{Registry: "example", Name: "charts/news"}, Version: "1.1.0", Digest: digests["1.1.0"]}
	check := func(track updaterapi.UpdateTrack) (coreapi.Application, error) {
		return selectArtifact(t.Context(), r, app, track, false, "", nil, server.Client().Transport)
	}
	for expr, want := range map[string]string{"patch": "1.1.1", "minor": "1.9.0", "stable": "2.0.0", "1.x": "1.9.0", ">=1.1.0 <1.2.0": "1.1.1", "<1.1.0": "1.1.0"} {
		next, err := check(updaterapi.UpdateTrack{Semver: expr})
		if err != nil || next.Version != want || next.Digest != digests[want] {
			t.Errorf("track %q: got %v, %v", expr, next, err)
		}
	}
	main := updaterapi.UpdateTrack{Tag: "main"}
	next, err := check(main)
	if err != nil || next.Version != app.Version || next.Digest != dev {
		t.Fatal("did not select same-version rebuild", next, err)
	}
	app = next
	if _, err := check(updaterapi.UpdateTrack{Semver: "1.1.0"}); err == nil {
		t.Fatal("replaced a stable pin with different content")
	}
	app.Version, app.Digest = "1.1.1", digests["1.1.1"]
	if _, err := check(main); err == nil {
		t.Fatal("downgraded from a moving tag")
	}
}
