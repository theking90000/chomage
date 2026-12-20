package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/theking90000/chomage/configuration/editor"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/gitaccess"
	strict "sigs.k8s.io/json"
)

type request struct {
	Base       string             `json:"baseRevision"`
	Operations []editor.Operation `json:"operations"`
	Approval   string             `json:"approval,omitempty"`
}

type declaration = intent.Resource[map[string]any]

func answer(w http.ResponseWriter, data any) {
	b, err := json.Marshal(data)
	if err != nil || gitaccess.ContainsPrivateKey(b) {
		http.Error(w, "cannot return this declaration", 422)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(b)
}

func (s *server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /livez", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	for _, path := range []string{"GET /v1/resources", "GET /v1/resources/{kind}", "GET /v1/resources/{kind}/{name}", "POST /v1/transactions/preview", "POST /v1/transactions"} {
		mux.HandleFunc(path, s.handle)
	}
	return mux
}

func (s *server) handle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(r.Context(), 150*time.Second)
	defer cancel()
	auth := r.Header.Get("Authorization")
	if !s.authorized(ctx, auth) {
		http.Error(w, "editor client identity required", 403)
		return
	}
	var req request
	if r.Method == http.MethodPost {
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, intent.MaxBundle))
		problems, decode := strict.UnmarshalStrict(data, &req)
		if err != nil || decode != nil || len(problems) != 0 || req.Base == "" || len(req.Operations) == 0 || gitaccess.ContainsPrivateKey(data) {
			http.Error(w, "invalid transaction", 400)
			return
		}
		for _, op := range req.Operations {
			if !editable(editor.Identity{Kind: op.Kind, Name: op.Name}) {
				http.Error(w, "protected declaration", 403)
				return
			}
		}
	}
	// Bound scratch usage. Cross-process concurrency is resolved by Git.
	select {
	case s.busy <- struct{}{}:
		defer func() { <-s.busy }()
	default:
		http.Error(w, "editor busy", 503)
		return
	}
	profile, err := os.MkdirTemp("", "profile-")
	if err != nil {
		http.Error(w, "scratch space unavailable", 503)
		return
	}
	defer os.RemoveAll(profile)
	g, err := s.resolve(ctx, profile)
	if err != nil {
		http.Error(w, "cannot verify Flux binding", 503)
		return
	}
	repo, err := gitaccess.Fetch(ctx, profile, g.URL)
	if err != nil {
		http.Error(w, "cannot read a valid instance from main", 503)
		return
	}
	defer repo.Close()
	base := repo.Revision()
	files := repo.Files()
	config, err := files.Draft()
	if err != nil || config.GitOps == nil || config.GitOps.SyncNamespace != s.binding.Namespace || config.GitOps.WorkloadNamespace != g.Workloads {
		http.Error(w, "instance does not match the live binding", 409)
		return
	}
	before, err := editor.List(files)
	if err != nil {
		http.Error(w, "invalid declarations", 422)
		return
	}
	if r.Method != http.MethodPost {
		list(w, r, base, before)
		return
	}
	if req.Base != base {
		http.Error(w, "main changed, refresh and review again", 409)
		return
	}
	next, err := editor.Prepare(files, req.Operations)
	if err != nil {
		http.Error(w, "invalid transaction or inconsistent resulting collection", 422)
		return
	}
	after, err := editor.List(next)
	if err != nil || !permitted(before, after, req.Operations) {
		http.Error(w, "unexpected declaration changes", 403)
		return
	}
	diff, err := repo.Prepare(ctx, next)
	if err != nil {
		http.Error(w, "cannot prepare a reviewable Git change", 422)
		return
	}
	approval := s.approval(g, base, diff)
	if r.Pattern == "POST /v1/transactions/preview" {
		changes := []map[string]any{}
		for _, op := range req.Operations {
			id := editor.Identity{Kind: op.Kind, Name: op.Name}
			if !reflect.DeepEqual(before[id], after[id]) {
				changes = append(changes, map[string]any{"kind": id.Kind, "name": id.Name, "before": before[id], "after": after[id]})
			}
		}
		answer(w, map[string]any{"baseRevision": base, "changes": changes, "approval": approval})
		return
	}
	if !hmac.Equal([]byte(approval), []byte(req.Approval)) {
		http.Error(w, "preview this transaction again", 409)
		return
	}
	fresh, err := s.resolve(ctx, "")
	if err != nil || fresh != g || !s.authorized(ctx, auth) {
		http.Error(w, "access changed, refresh and review again", 403)
		return
	}
	revision, err := repo.Publish(ctx, "Update "+config.Cluster.Name+" applications")
	if errors.Is(err, gitaccess.ErrRevision) {
		http.Error(w, "main changed, refresh and review again", 409)
		return
	}
	if err != nil {
		http.Error(w, "publication unconfirmed, check main before retrying", 502)
		return
	}
	answer(w, map[string]any{"revision": revision, "changed": revision != base})
}

func (s *server) approval(g grant, base string, diff []byte) string {
	// Bind approval to the entire diff. Show only authorized resource changes,
	// never the raw patch context of a document adjacent to a Key.
	mac := hmac.New(sha256.New, s.reviewKey[:])
	_ = json.NewEncoder(mac).Encode(g)
	mac.Write([]byte(base))
	mac.Write(diff)
	return hex.EncodeToString(mac.Sum(nil))
}

func list(w http.ResponseWriter, r *http.Request, base string, declarations map[editor.Identity]map[string]any) {
	resources := []declaration{}
	kind, name := r.PathValue("kind"), r.PathValue("name")
	for id, spec := range declarations {
		if editable(id) && (kind == "" || kind == id.Kind) && (name == "" || name == id.Name) {
			resources = append(resources, intent.NewResource(id.Kind, id.Name, spec))
		}
	}
	if name != "" && len(resources) == 0 {
		http.NotFound(w, r)
		return
	}
	slices.SortFunc(resources, func(a, b declaration) int { return strings.Compare(a.Metadata.Name, b.Metadata.Name) })
	answer(w, map[string]any{"revision": base, "resources": resources})
}

// A client controls ordinary application code. It cannot change the platform,
// a registry, credentials, or the bootstrap-owned identities and permissions.
func editable(id editor.Identity) bool {
	return id.Kind == "Application" && !intent.BootstrapApplication(id.Name)
}

func permitted(before, after map[editor.Identity]map[string]any, ops []editor.Operation) bool {
	remaining := maps.Clone(before)
	for _, op := range ops {
		id := editor.Identity{Kind: op.Kind, Name: op.Name}
		if !editable(id) {
			return false
		}
		if spec, exists := after[id]; exists {
			remaining[id] = spec
		} else {
			delete(remaining, id)
		}
	}
	return reflect.DeepEqual(remaining, after)
}
