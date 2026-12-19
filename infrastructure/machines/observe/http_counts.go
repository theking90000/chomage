package observe

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
)

// HTTPCounts belongs to one CLI run, even when it opens several clients.
// Only numeric totals survive a request. LIST is a subset of HTTP GET.
type HTTPCounts struct {
	total, get, list, post, patch, throttled atomic.Uint64
}

type countsKey struct{}

func (c *HTTPCounts) WithContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, countsKey{}, c)
}

func (c *HTTPCounts) String() string {
	return fmt.Sprintf("Kubernetes HTTP · %d requests · GET %d (LIST %d) · POST %d · PATCH %d · 429 responses %d",
		c.total.Load(), c.get.Load(), c.list.Load(), c.post.Load(), c.patch.Load(), c.throttled.Load())
}

type countingTransport struct{ http.RoundTripper }

func (t countingTransport) CloseIdleConnections() {
	if closer, ok := t.RoundTripper.(interface{ CloseIdleConnections() }); ok {
		closer.CloseIdleConnections()
	}
}

func (t countingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	c, _ := r.Context().Value(countsKey{}).(*HTTPCounts)
	if c == nil {
		return t.RoundTripper.RoundTrip(r)
	}
	c.total.Add(1)
	switch r.Method {
	case http.MethodGet:
		c.get.Add(1)
		if collectionPath(r.URL.Path) {
			c.list.Add(1)
		}
	case http.MethodPost:
		c.post.Add(1)
	case http.MethodPatch:
		c.patch.Add(1)
	}
	resp, err := t.RoundTripper.RoundTrip(r)
	if resp != nil && resp.StatusCode == http.StatusTooManyRequests {
		c.throttled.Add(1)
	}
	return resp, err
}

// The native client reads core and grouped collections, optionally scoped
// to a namespace. A named object, readiness or version probe is not a LIST.
func collectionPath(path string) bool {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	switch {
	case len(parts) >= 3 && parts[0] == "api":
		parts = parts[2:]
	case len(parts) >= 4 && parts[0] == "apis":
		parts = parts[3:]
	default:
		return false
	}
	return len(parts) == 1 || len(parts) == 3 && parts[0] == "namespaces"
}
