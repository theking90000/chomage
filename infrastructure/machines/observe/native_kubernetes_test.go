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
			cfg := &rest.Config{Host: "https://example.invalid"}
			cfg.NegotiatedSerializer = unstructuredscheme.NewUnstructuredNegotiatedSerializer()
			api, err := rest.UnversionedRESTClientForConfigAndClient(cfg, httpClient)
			if err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			_, err = (&Kubernetes{api: api}).Request(t.Context(), tc.method, "/apis/source.toolkit.fluxcd.io/v1/externalartifacts", nil, 1024)
			if calls != tc.calls || time.Since(start) != tc.wait || (err != nil && !apierrors.IsTooManyRequests(err)) || (err == nil) != (tc.calls > tc.rejections) {
				t.Fatalf("%s after %d requests and %s: %v", tc.method, calls, time.Since(start), err)
			}
		})
	}
}
