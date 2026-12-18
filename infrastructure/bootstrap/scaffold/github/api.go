package github

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

const origin = "https://api.github.com/repos/"

func newTransport() *http.Transport {
	return &http.Transport{
		DialContext:            (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
		TLSClientConfig:        &tls.Config{ServerName: "api.github.com", MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:    10 * time.Second,
		ResponseHeaderTimeout:  15 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
		DisableCompression:     true,
		DisableKeepAlives:      true,
	}
}

func validToken(b []byte) bool {
	if len(b) == 0 || len(b) > 8192 {
		return false
	}
	for _, c := range b {
		if c < 33 || c > 126 {
			return false
		}
	}
	return true
}

type api struct {
	repo      string
	token     []byte
	runner    http.RoundTripper
	id, owner int64
}

func (a api) endpoint() string { return origin + a.repo }

var errResponse = errors.New("unexpected GitHub API response")

// RoundTrip performs exactly one HTTP transaction. There is no redirect
// handler, ambient proxy, URL supplied by the server, or automatic POST retry.
// Reject paginated responses to avoid acting on an incomplete key inventory.
func (a api) call(ctx context.Context, suffix string, add *createKey, out any) error {
	method, status := http.MethodGet, http.StatusOK
	var body io.Reader
	if add != nil {
		b, err := json.Marshal(add)
		if err != nil {
			return errResponse
		}
		method, status, body = http.MethodPost, http.StatusCreated, bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.endpoint()+suffix, body)
	if err != nil || ctx.Err() != nil {
		return errResponse
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "chomage-bootstrap")
	req.Header.Set("X-GitHub-Api-Version", "2026-03-10")
	req.Header.Set("Cache-Control", "no-cache")
	if add != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+string(a.token))
	resp, err := a.runner.RoundTrip(req)
	if err != nil || resp == nil || resp.Body == nil {
		return errResponse
	}
	defer resp.Body.Close()
	if resp.StatusCode != status || len(resp.Header.Values("Link")) != 0 {
		return errResponse
	}
	const limit = 2 << 20
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(b) > limit || json.Unmarshal(b, out) != nil {
		return errResponse
	}
	return nil
}

type repositoryInfo struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	FullName   string `json:"full_name"`
	URL        string `json:"url"`
	Private    bool   `json:"private"`
	Visibility string `json:"visibility"`
	Fork       *bool  `json:"fork"`
	Archived   *bool  `json:"archived"`
	Disabled   *bool  `json:"disabled"`
	Owner      struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
	} `json:"owner"`
	Permissions struct {
		Admin bool `json:"admin"`
	} `json:"permissions"`
}

func (a *api) checkRepository(ctx context.Context) error {
	var r repositoryInfo
	owner, name, _ := strings.Cut(a.repo, "/")
	if a.call(ctx, "", nil, &r) != nil || r.FullName != a.repo || r.URL != a.endpoint() ||
		r.Owner.Login != owner || r.Name != name || r.ID <= 0 || r.Owner.ID <= 0 ||
		!r.Private || r.Visibility != "private" || !r.Permissions.Admin ||
		r.Fork == nil || *r.Fork || r.Archived == nil || *r.Archived || r.Disabled == nil || *r.Disabled {
		return errors.New("cannot verify the exact active private non-fork GitHub repository and current admin access")
	}
	if a.id != 0 && (a.id != r.ID || a.owner != r.Owner.ID) {
		return errors.New("GitHub repository or owner identity changed, verify the destination before retrying")
	}
	a.id, a.owner = r.ID, r.Owner.ID
	return nil
}
