package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/theking90000/chomage/integrations/gitaccess"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/configuration/transactions"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	authz "k8s.io/api/authorization/v1"
	strict "sigs.k8s.io/json"
)

type request struct {
	Base       string                   `json:"baseRevision"`
	Operations []transactions.Operation `json:"operations"`
	Approval   string                   `json:"approval,omitempty"`
}

type declaration = resources.Resource[map[string]any]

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
	for _, path := range []string{"GET /v1/resources", "GET /v1/resources/{group}/{kind}", "GET /v1/resources/{group}/{kind}/{name}", "POST /v1/transactions/preview", "POST /v1/transactions"} {
		mux.HandleFunc(path, s.handle)
	}
	return mux
}

func deny(w http.ResponseWriter, err error) {
	if errors.Is(err, errReview) {
		http.Error(w, "cannot verify editor access", http.StatusServiceUnavailable)
		return
	}
	http.Error(w, "editor access denied", http.StatusForbidden)
}

func (s *server) handle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(r.Context(), 150*time.Second)
	defer cancel()
	auth := r.Header.Get("Authorization")
	subject, err := s.authenticate(ctx, auth)
	if err != nil {
		deny(w, err)
		return
	}
	var req request
	var checks []permission
	id := resources.ResourceID{Group: r.PathValue("group"), Kind: r.PathValue("kind"), Name: r.PathValue("name")}
	if r.Method == http.MethodPost {
		data, readErr := io.ReadAll(http.MaxBytesReader(w, r.Body, resources.MaxBundle))
		problems, decode := strict.UnmarshalStrict(data, &req)
		if readErr != nil || decode != nil || len(problems) != 0 || req.Base == "" || len(req.Operations) == 0 || gitaccess.ContainsPrivateKey(data) {
			http.Error(w, "invalid transaction", 400)
			return
		}
		checks, err = requested(req.Operations)
	}
	if err == nil {
		err = s.preflight(ctx, subject, id, checks)
	}
	if err != nil {
		deny(w, err)
		return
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
	access := s.access(ctx, id, checks)
	var view visibility
	if r.Method == http.MethodPost {
		err = access.require(ctx, subject, checks)
	} else {
		view, err = access.reads(ctx, subject, id)
	}
	if err != nil {
		deny(w, err)
		return
	}
	before, err := instance.List(files, access.schemas)
	if err != nil {
		http.Error(w, "invalid declarations", 422)
		return
	}
	if r.Method != http.MethodPost {
		view.list(w, r, base, before)
		return
	}
	if req.Base != base {
		http.Error(w, "main changed, refresh and review again", 409)
		return
	}
	next, err := instance.Prepare(files, req.Operations, access.schemas)
	if err != nil {
		http.Error(w, "invalid transaction or inconsistent resulting collection", 422)
		return
	}
	after, err := instance.List(next, access.schemas)
	if err != nil {
		http.Error(w, "unexpected declaration changes", 403)
		return
	}
	extra, err := additional(before, after, req.Operations)
	if err == nil {
		err = access.require(ctx, subject, extra)
	}
	if err != nil {
		deny(w, err)
		return
	}
	diff, err := repo.Prepare(ctx, next)
	if err != nil {
		http.Error(w, "cannot prepare a reviewable Git change", 422)
		return
	}
	approval := access.approval(subject, g, base, diff)
	if r.Pattern == "POST /v1/transactions/preview" {
		changes := []map[string]any{}
		for _, op := range req.Operations {
			id := op.Identity()
			if !reflect.DeepEqual(before[id], after[id]) {
				changes = append(changes, map[string]any{"group": id.Group, "kind": id.Kind, "name": id.Name, "before": previewSpec(id, before[id]), "after": previewSpec(id, after[id])})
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
	if err != nil || fresh != g {
		http.Error(w, "access changed, refresh and review again", 403)
		return
	}
	current, err := s.authenticate(ctx, auth)
	if err == nil && (current.User != subject.User || current.UID != subject.UID) {
		err = errAccess
	}
	if err == nil {
		access = s.access(ctx, id, checks)
		if !hmac.Equal([]byte(access.approval(current, g, base, diff)), []byte(approval)) {
			http.Error(w, "resource schemas changed, preview this transaction again", 409)
			return
		}
		err = access.require(ctx, current, append(checks, extra...))
	}
	if err != nil {
		deny(w, err)
		return
	}
	revision, err := repo.Publish(ctx, "Update "+repo.ClusterName()+" resources")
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

func (s authorization) approval(subject authz.SubjectAccessReviewSpec, g grant, base string, diff []byte) string {
	// Bind approval to the entire diff. Show only authorized resource changes,
	// never the raw patch context of a document adjacent to a Key.
	mac := hmac.New(sha256.New, s.reviewKey[:])
	_ = json.NewEncoder(mac).Encode([]string{subject.User, subject.UID})
	_ = json.NewEncoder(mac).Encode(g)
	// A provider or contract can change without a Git revision change.
	_ = json.NewEncoder(mac).Encode(s.schemas.ExternalDefinitions())
	mac.Write([]byte(base))
	mac.Write(diff)
	return hex.EncodeToString(mac.Sum(nil))
}

func (view visibility) list(w http.ResponseWriter, r *http.Request, base string, declarations specs) {
	items := []declaration{}
	name := r.PathValue("name")
	for id, spec := range declarations {
		if version := view.kinds[id.GroupKind()]; version != "" && (name == "" || name == id.Name) {
			items = append(items, declaration{
				APIVersion: version, Kind: id.Kind, Metadata: resources.Metadata{Name: id.Name},
				Spec: visibleSpec(id, spec, view.ciphertext),
			})
		}
	}
	if name != "" && len(items) == 0 {
		http.NotFound(w, r)
		return
	}
	slices.SortFunc(items, func(a, b declaration) int {
		if a.APIVersion != b.APIVersion {
			return strings.Compare(a.APIVersion, b.APIVersion)
		}
		if a.Kind != b.Kind {
			return strings.Compare(a.Kind, b.Kind)
		}
		return strings.Compare(a.Metadata.Name, b.Metadata.Name)
	})
	answer(w, map[string]any{"revision": base, "resources": items})
}

// Key previews never echo encrypted credentials, even when a caller can
// retrieve ciphertext separately. Show a fingerprint so rotations are visible.
func previewSpec(id resources.ResourceID, spec map[string]any) map[string]any {
	visible := visibleSpec(id, spec, false)
	if id.Group == coreapi.Group && id.Kind == "Key" && spec != nil {
		value, _ := spec["encrypted"].(string)
		digest := sha256.Sum256([]byte(value))
		visible["encryptedSHA256"] = hex.EncodeToString(digest[:])
	}
	return visible
}

func visibleSpec(id resources.ResourceID, spec map[string]any, ciphertext bool) map[string]any {
	if spec == nil || id.Group != coreapi.Group || id.Kind != "Key" || ciphertext {
		return spec
	}
	return map[string]any{"type": spec["type"]}
}
