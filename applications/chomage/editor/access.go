package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	kustomize "github.com/fluxcd/kustomize-controller/api/v1"
	source "github.com/fluxcd/source-controller/api/v1"
	"github.com/theking90000/chomage/configuration/intent"
	auth "k8s.io/api/authentication/v1"
)

var errAccess = errors.New("editor access unavailable")

func (s *server) authorized(ctx context.Context, header string) bool {
	token, ok := strings.CutPrefix(header, "Bearer ")
	if !ok || token == "" {
		return false
	}
	review := auth.TokenReview{Spec: auth.TokenReviewSpec{Token: token, Audiences: []string{namespace}}}
	if s.kube.Create(ctx, &review) != nil {
		return false
	}
	status := review.Status
	return status.Authenticated && status.Error == "" && slices.Contains(status.Audiences, namespace) &&
		status.User.Username == "system:serviceaccount:"+namespace+":"+namespace+"-client"
}

// Ignore status churn, but invalidate review on credential rotation, object
// replacement or any change to the live source or sync specification.
type grant struct {
	URL, Workloads, SourceUID, SyncUID string
	SourceGeneration, SyncGeneration   int64
	Credentials                        [32]byte
}

func (s *server) resolve(ctx context.Context, profile string) (grant, error) {
	var repo source.GitRepository
	var sync kustomize.Kustomization
	if s.kube.Get(ctx, s.binding, &repo) != nil || s.kube.Get(ctx, s.binding, &sync) != nil {
		return grant{}, errAccess
	}
	ref := repo.Spec.Reference
	from := sync.Spec.SourceRef
	if repo.DeletionTimestamp != nil || sync.DeletionTimestamp != nil || repo.Spec.Suspend || sync.Spec.Suspend ||
		ref == nil || *ref != (source.GitRepositoryRef{Branch: "main"}) || repo.Spec.SecretRef == nil || repo.Spec.SecretRef.Name != "git-reader" ||
		from.Kind != "GitRepository" || from.Name != repo.Name || (from.Namespace != "" && from.Namespace != repo.Namespace) ||
		sync.Spec.Path != "./" || sync.Spec.ServiceAccountName != "chomage-reconcile" ||
		!intent.Name(sync.Spec.TargetNamespace) || sync.Spec.SourceRef.APIVersion != "" && sync.Spec.SourceRef.APIVersion != "source.toolkit.fluxcd.io/v1" {
		return grant{}, errAccess
	}
	g := grant{URL: repo.Spec.URL, Workloads: sync.Spec.TargetNamespace, SourceUID: string(repo.UID), SyncUID: string(sync.UID), SourceGeneration: repo.Generation, SyncGeneration: sync.Generation}
	h := sha256.New()
	var reader, hosts []byte
	for _, role := range []string{"git-reader", "git-writer"} {
		dir := filepath.Join("/var/run/chomage", role)
		url, e := os.ReadFile(filepath.Join(dir, "repository"))
		key, k := os.ReadFile(filepath.Join(dir, "identity"))
		pin, p := os.ReadFile(filepath.Join(dir, "known_hosts"))
		if e != nil || k != nil || p != nil || string(url) != g.URL || len(key) == 0 || len(pin) == 0 {
			return grant{}, errAccess
		}
		if reader == nil {
			reader, hosts = key, pin
		} else if bytes.Equal(reader, key) || !bytes.Equal(hosts, pin) {
			return grant{}, errAccess
		}
		h.Write(key)
		if profile != "" && os.WriteFile(filepath.Join(profile, role), key, 0600) != nil {
			return grant{}, errAccess
		}
	}
	h.Write(hosts)
	copy(g.Credentials[:], h.Sum(nil))
	if profile != "" && os.WriteFile(filepath.Join(profile, "known_hosts"), hosts, 0600) != nil {
		return grant{}, errAccess
	}
	return g, nil
}
