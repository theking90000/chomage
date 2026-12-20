// Package release verifies OCI artifacts for bootstrap and discovers the
// initial platform pin only during an explicit Registry edit.
package release

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	oci "github.com/opencontainers/image-spec/specs-go/v1"
	"golang.org/x/mod/semver"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/registry/remote"
	"oras.land/oras-go/v2/registry/remote/auth"
	"oras.land/oras-go/v2/registry/remote/errcode"

	"github.com/theking90000/chomage/configuration/intent"
)

func candidates(tags []string) []string {
	var stable []string
	for _, tag := range tags {
		v := "v" + tag
		if len(tag) <= 128 && semver.Canonical(v) == v && semver.Prerelease(v) == "" {
			stable = append(stable, tag)
		}
	}
	slices.SortFunc(stable, func(a, b string) int { return semver.Compare("v"+b, "v"+a) })
	return slices.Compact(stable)
}

// Guard the token exchange as well as registry requests. A bearer challenge
// can specify an arbitrary realm. Blob storage redirects may leave the host,
// but must never carry the registry Authorization header.
type pullTransport struct {
	host, scope string
	base        http.RoundTripper
}

func (t pullTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "https" || req.URL.User != nil || (req.URL.Host != t.host && (req.Response == nil || req.Header.Get("Authorization") != "")) {
		return nil, errors.New("unsafe registry request")
	}
	for _, scope := range req.URL.Query()["scope"] {
		if scope != t.scope {
			return nil, errors.New("expected pull scope")
		}
	}
	return t.base.RoundTrip(req)
}

func pullRepository(host, path, user string, token []byte, transport http.RoundTripper) (*remote.Repository, error) {
	repo, err := remote.NewRepository(path)
	if err != nil {
		return nil, errors.New("invalid OCI repository")
	}
	client := &http.Client{
		Transport: pullTransport{host: host, scope: auth.ScopeRepository(repo.Reference.Repository, auth.ActionPull), base: transport},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("too many redirects")
			}
			if req.URL.Host != host {
				req.Header.Del("Authorization")
			}
			return nil
		},
	}
	repo.Client = &auth.Client{
		Client:     client,
		Credential: auth.StaticCredential(host, auth.Credential{Username: user, Password: string(token)}),
		Cache:      auth.NewCache(),
	}
	return repo, nil
}

// Discover proposes the highest stable release this installer can consume.
func Discover(ctx context.Context, r intent.Registry, pkg intent.Package, user string, token []byte) (intent.Application, error) {
	return discover(ctx, r, pkg, user, token, http.DefaultTransport)
}

func discover(ctx context.Context, r intent.Registry, pkg intent.Package, user string, token []byte, transport http.RoundTripper) (intent.Application, error) {
	var none intent.Application
	path, ok := r.Path(pkg)
	if !ok || user == "" || len(token) == 0 {
		return none, errors.New("release discovery requires a registry and pull login")
	}
	repo, err := pullRepository(r.Host(), path, user, token, transport)
	if err != nil {
		return none, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	var tags []string
	err = repo.Tags(ctx, "", func(page []string) error {
		if page == nil && len(tags) > 0 {
			return errors.New("incomplete tag listing")
		}
		if len(tags)+len(page) > 100000 {
			return errors.New("too many tags")
		}
		tags = append(tags, page...)
		return ctx.Err()
	})
	if err != nil {
		return none, failure(ctx, err, "list tags in "+repo.Reference.String())
	}
	for _, version := range candidates(tags) {
		digest, err := inspect(ctx, repo, version)
		if err != nil {
			return none, failure(ctx, err, "verify release "+version+" in "+repo.Reference.String())
		}
		if digest != "" {
			return intent.Application{Package: pkg, Version: version, Digest: digest}, ctx.Err()
		}
	}
	return none, errors.New("no compatible stable Chomage release found in " + repo.Reference.String())
}

var errArchive = errors.New("cannot read the release archive")

// Never include registry response bodies, redirect URLs or transport errors.
func failure(ctx context.Context, err error, action string) error {
	if ctx.Err() != nil {
		return fmt.Errorf("cannot %s, %w", action, ctx.Err())
	}
	if errors.Is(err, errArchive) {
		return fmt.Errorf("cannot %s, %w", action, errArchive)
	}
	if errors.Is(err, content.ErrMismatchedDigest) {
		return fmt.Errorf("cannot %s, OCI content digest mismatch", action)
	}
	var response *errcode.ErrorResponse
	if errors.As(err, &response) {
		return fmt.Errorf("cannot %s (HTTP %d), check repository and pull access", action, response.StatusCode)
	}
	return fmt.Errorf("cannot %s, check registry connectivity, pull access and artifact integrity", action)
}

// Read the manifest at the immutable digest advertised for this exact tag.
// A valid artifact of another kind cannot supply a compatible manifest.
func manifest(ctx context.Context, repo *remote.Repository, version string) (string, oci.Manifest, error) {
	var m oci.Manifest
	desc, err := repo.Resolve(ctx, version)
	if err != nil {
		return "", m, err
	}
	raw, err := fetch(ctx, repo.Manifests(), desc)
	if err != nil || desc.MediaType != oci.MediaTypeImageManifest {
		return "", m, err
	}
	if json.Unmarshal(raw, &m) != nil {
		return "", m, errors.New("invalid OCI manifest")
	}
	return desc.Digest.String(), m, nil
}

// Only a verified, incompatible artifact allows trying the next tag.
func inspect(ctx context.Context, repo *remote.Repository, version string) (string, error) {
	digest, m, err := manifest(ctx, repo, version)
	if err != nil {
		return "", err
	}
	if m.SchemaVersion != 2 || m.Config.MediaType != "application/vnd.cncf.flux.config.v1+json" ||
		len(m.Layers) != 1 || m.Layers[0].MediaType != "application/vnd.cncf.flux.content.v1.tar+gzip" {
		return "", nil
	}
	if !intent.Digest(m.Config.Digest.String()) || m.Config.Size < 0 {
		return "", errors.New("invalid config descriptor")
	}
	layer, err := fetch(ctx, repo.Blobs(), m.Layers[0])
	if err != nil {
		return "", err
	}
	ok, err := compatible(layer)
	if err != nil {
		return "", fmt.Errorf("%w: %w", errArchive, err)
	}
	if !ok {
		return "", nil
	}
	return digest, nil
}

func fetch(ctx context.Context, source content.Fetcher, desc oci.Descriptor) ([]byte, error) {
	if !intent.Digest(desc.Digest.String()) || desc.Size < 0 || desc.Size > 4<<20 {
		return nil, errors.New("invalid release descriptor")
	}
	// Fetch by digest, checking the byte count and hash before parsing.
	return content.FetchAll(ctx, source, desc)
}
