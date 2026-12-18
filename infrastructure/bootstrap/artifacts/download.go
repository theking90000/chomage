package artifacts

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"time"
)

// GitHub serves these assets through a signed, expiring CDN URL. Only the
// exact repository and a single redirect are accepted. Never log the query.
var cdnPath = regexp.MustCompile(`^/github-production-release-asset/109451092/[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

func releaseLocation(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Host == "release-assets.githubusercontent.com" &&
		u.User == nil && u.Fragment == "" && u.RawPath == "" && u.RawQuery != "" && cdnPath.MatchString(u.Path)
}

// Fetch returns a verified cache path. Missing bytes are downloaded once.
// Unsafe or corrupted entries are preserved for review and never reused.
// Use Open immediately before consumption to hold a verified file descriptor.
func Fetch(ctx context.Context, cacheDir string, asset Asset) (string, error) {
	if !asset.pinned() {
		return "", ErrUnpinned
	}
	tr := &http.Transport{
		DialContext:            (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:    10 * time.Second,
		ResponseHeaderTimeout:  20 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
		DisableCompression:     true,
	}
	defer tr.CloseIdleConnections()
	return fetch(ctx, cacheDir, asset, tr)
}

func download(ctx context.Context, tr http.RoundTripper, a Asset) (io.ReadCloser, error) {
	endpoint := a.URL
	for hop := 0; hop <= 1; hop++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, ErrDownload
		}
		req.Header.Set("Accept-Encoding", "identity")
		req.Header.Set("User-Agent", "chomage-bootstrap")
		resp, err := tr.RoundTrip(req)
		if err != nil || resp == nil || resp.Body == nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, ErrDownload
		}
		if resp.StatusCode == http.StatusOK {
			encoding := resp.Header.Get("Content-Encoding")
			if (encoding != "" && encoding != "identity") || resp.Uncompressed || resp.Header.Get("Content-Range") != "" {
				resp.Body.Close()
				return nil, ErrDownload
			}
			if resp.ContentLength >= 0 && resp.ContentLength != a.Size {
				resp.Body.Close()
				return nil, ErrIntegrity
			}
			return resp.Body, nil
		}
		resp.Body.Close()
		loc := resp.Header.Values("Location")
		if hop != 0 || resp.StatusCode != http.StatusFound || len(loc) != 1 || !releaseLocation(loc[0]) {
			return nil, ErrDownload
		}
		endpoint = loc[0]
	}
	return nil, ErrDownload
}
