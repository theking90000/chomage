package observe

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured/unstructuredscheme"
	"k8s.io/client-go/rest"
	restfake "k8s.io/client-go/rest/fake"
)

func TestCollectionPath(t *testing.T) {
	for path, list := range map[string]bool{
		"/version": false, "/readyz": false,
		"/api/v1/namespaces": true, "/api/v1/namespaces/kube-system": false,
		"/api/v1/namespaces/sync/secrets/git-reader":                         false,
		"/apis/apps/v1/namespaces/flux-system/deployments":                   true,
		"/apis/apps/v1/namespaces/flux-system/deployments/source-controller": false,
	} {
		if collectionPath(path) != list {
			t.Errorf("incorrect LIST classification for %s", path)
		}
	}
}

func TestThrottledKubernetesRequests(t *testing.T) {
	for _, tc := range []struct {
		method, retryAfter string
		rejections, calls  int
		wait               time.Duration
	}{
		{"GET", "2", 1, 2, 2 * time.Second},
		{"GET", "", 4, 4, 7 * time.Second},
		{"POST", "2", 1, 1, 0},
		{"PATCH", "2", 1, 1, 0},
	} {
		synctest.Test(t, func(t *testing.T) {
			calls := 0
			httpClient := restfake.CreateHTTPClient(func(*http.Request) (*http.Response, error) {
				calls++
				resp := &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("{}"))}
				if calls <= tc.rejections {
					resp.StatusCode = 429
					if tc.retryAfter != "" {
						resp.Header.Set("Retry-After", tc.retryAfter)
					}
				}
				return resp, nil
			})
			var counts HTTPCounts
			httpClient.Transport = countingTransport{httpClient.Transport}
			cfg := &rest.Config{Host: "https://example.invalid"}
			cfg.NegotiatedSerializer = unstructuredscheme.NewUnstructuredNegotiatedSerializer()
			api, err := rest.UnversionedRESTClientForConfigAndClient(cfg, httpClient)
			if err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			_, err = (&Kubernetes{api: api}).Request(counts.WithContext(t.Context()), tc.method, "/apis/source.toolkit.fluxcd.io/v1/externalartifacts", nil, 1024)
			if counts.total.Load() != uint64(calls) || counts.throttled.Load() != uint64(tc.rejections) ||
				counts.get.Load()+counts.post.Load()+counts.patch.Load() != uint64(calls) || counts.list.Load() != counts.get.Load() {
				t.Fatal(counts.String())
			}
			if calls != tc.calls || time.Since(start) != tc.wait || (err != nil && !apierrors.IsTooManyRequests(err)) || (err == nil) != (tc.calls > tc.rejections) {
				t.Fatalf("%s after %d requests and %s: %v", tc.method, calls, time.Since(start), err)
			}
		})
	}
}
