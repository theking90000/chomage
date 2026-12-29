package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/theking90000/chomage/packages/git/editor"
)

type change struct {
	Operation  string         `json:"operation"`
	APIVersion string         `json:"apiVersion"`
	Kind       string         `json:"kind"`
	Name       string         `json:"name"`
	Spec       map[string]any `json:"spec"`
}

func (c change) apply(b *editor.Branch) error {
	id := editor.ID{APIVersion: c.APIVersion, Kind: c.Kind, Name: c.Name}
	switch c.Operation {
	case "create":
		return b.Create(id, c.Spec, nil)
	case "patch":
		return b.Patch(id, c.Spec)
	case "delete":
		if c.Spec == nil {
			return b.Delete(id)
		}
	}
	return errors.New("invalid change")
}

type request struct {
	editor.Review
	Changes []change `json:"changes"`
	Message string   `json:"message"`
}

func (s server) routes() http.Handler {
	mux := http.NewServeMux()
	for _, pattern := range []string{"GET /resources", "GET /resources/{version}/{kind}/{name}", "POST /preview", "POST /publish"} {
		mux.HandleFunc(pattern, s.handle)
	}
	return mux
}

func reply(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(data)
}

func (s server) handle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	fail := func(status int, msg string) { reply(w, status, map[string]string{"error": msg}) }
	// Reject browser requests and DNS rebinding through a local port-forward.
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = r.Host
	}
	if (host != "localhost" && host != "127.0.0.1" && host != "::1") || r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" {
		fail(403, "use a local Kubernetes port-forward")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	var req request
	publish := r.URL.Path == "/publish"
	if r.Method == http.MethodPost {
		media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if media != "application/json" {
			fail(415, "expected application/json")
			return
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20))
		dec.DisallowUnknownFields()
		dec.UseNumber()
		if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF || req.Base == "" || len(req.Changes) == 0 {
			fail(400, "expected a base commit and changes")
			return
		}
		if publish && (req.URL == "" || req.Branch == "" || req.Diff == "" || strings.TrimSpace(req.Message) == "") {
			fail(400, "include the preview and a commit message")
			return
		}
	}

	target, err := s.target(ctx)
	if err != nil {
		fail(503, err.Error())
		return
	}
	if publish && (req.URL != target.url || req.Branch != target.branch) {
		fail(409, "GitSync changed, preview again")
		return
	}
	b, err := target.open(ctx)
	if err != nil {
		fail(502, err.Error())
		return
	}
	if r.Method != http.MethodPost {
		result := map[string]any{"base": b.Base()}
		if name := r.PathValue("name"); name != "" {
			id := editor.ID{APIVersion: r.PathValue("version"), Kind: r.PathValue("kind"), Name: name}
			result["resource"], err = b.Get(id)
		} else {
			result["resources"], err = b.List()
		}
		if errors.Is(err, editor.ErrNotFound) {
			fail(404, "resource not found")
			return
		}
		if err != nil {
			fail(500, "cannot read declarations")
			return
		}
		reply(w, 200, result)
		return
	}
	if req.Base != b.Base() {
		fail(409, "branch moved, reload declarations")
		return
	}
	for _, c := range req.Changes {
		err = c.apply(b)
		if errors.Is(err, editor.ErrNotFound) {
			fail(404, "resource not found")
			return
		}
		if err != nil {
			fail(400, "invalid declaration change")
			return
		}
	}
	if !publish {
		review, err := b.Preview()
		if err != nil {
			fail(500, "cannot prepare diff")
			return
		}
		reply(w, 200, review)
		return
	}
	fresh, err := s.target(ctx)
	if err != nil {
		fail(503, err.Error())
		return
	}
	if fresh != target {
		fail(409, "GitSync changed, preview again")
		return
	}
	author := object.Signature{Name: "Chomage Git Editor", Email: "git-editor@chomage.invalid", When: time.Now()}
	hash, err := b.Publish(ctx, req.Review, req.Message, author)
	switch {
	case errors.Is(err, editor.ErrReview):
		fail(409, "review no longer matches, preview again")
	case err != nil && hash != "":
		reply(w, 502, map[string]string{"error": "push unconfirmed, check the branch before retrying", "candidate": hash})
	case err != nil:
		fail(500, "cannot create commit")
	default:
		reply(w, 200, map[string]string{"commit": hash})
	}
}
