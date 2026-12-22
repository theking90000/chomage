// Package release discovers the initial platform release and verifies exact OCI pins.
package release

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/blang/semver/v4"
	oci "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/registry/remote"
	"oras.land/oras-go/v2/registry/remote/auth"
	"oras.land/oras-go/v2/registry/remote/errcode"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
)

func candidates(tags []string) []semver.Version {
	var stable []semver.Version
	for _, tag := range tags {
		if len(tag) > 128 {
			continue
		}
		v, err := semver.Parse(tag)
		if err == nil && len(v.Pre) == 0 && len(v.Build) == 0 {
			stable = append(stable, v)
		}
	}
	slices.SortFunc(stable, func(a, b semver.Version) int { return b.Compare(a) })
	return slices.CompactFunc(stable, semver.Version.Equals)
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

// Discover proposes the highest stable release this installer can consume.
func Discover(ctx context.Context, r coreapi.Registry, pkg coreapi.Package, user string, token []byte) (coreapi.Application, error) {
	return discover(ctx, r, pkg, user, token, http.DefaultTransport)
}

func discover(ctx context.Context, r coreapi.Registry, pkg coreapi.Package, user string, token []byte, transport http.RoundTripper) (coreapi.Application, error) {
	if user == "" || len(token) == 0 {
		return coreapi.Application{}, errors.New("release discovery requires a registry and pull login")
	}
	var none coreapi.Application
	repo, err := repository(r, pkg, user, token, transport)
	if err != nil {
		return none, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	versions, err := listStable(ctx, repo)
	if err != nil {
		return none, err
	}
	for _, v := range versions {
		ref := v.String()
		version, digest, err := inspectPlatform(ctx, repo, ref)
		if err != nil && !errors.Is(err, ErrIncompatible) {
			return none, failure(ctx, err, "verify release "+ref+" in "+repo.Reference.String())
		}
		if digest == "" {
			continue
		}
		if ref != version {
			return none, errors.New("inconsistent package version")
		}
		return coreapi.Application{Package: pkg, Version: version, Digest: digest}, ctx.Err()
	}
	return none, errors.New("no compatible stable Chomage release found in " + repo.Reference.String())
}

// Metadata reads the version at the digest selected by Flux. A moving tag
// may have changed since that observation. No chart or bundle is downloaded.
func Metadata(ctx context.Context, r coreapi.Registry, pin coreapi.Application, platform bool, user string, token []byte) (string, error) {
	return metadata(ctx, r, pin, platform, user, token, http.DefaultTransport)
}

func metadata(ctx context.Context, r coreapi.Registry, pin coreapi.Application, platform bool, user string, token []byte, transport http.RoundTripper) (string, error) {
	if !coreapi.Digest(pin.Digest) {
		return "", errors.New("expected a manifest digest")
	}
	repo, err := repository(r, pin.Package, user, token, transport)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	m, digest, err := manifest(ctx, repo, pin.Digest)
	if err != nil {
		return "", failure(ctx, err, "read the selected manifest")
	}
	if digest == "" {
		return "", ErrIncompatible
	}
	var version string
	if platform {
		if !platformManifest(m) || !coreapi.Digest(m.Layers[0].Digest.String()) || m.Layers[0].Size <= 0 {
			return "", ErrIncompatible
		}
		version = m.Annotations[oci.AnnotationVersion]
	} else {
		chart, layer, err := helmChart(ctx, repo, m)
		if err != nil {
			return "", failure(ctx, err, "read the Helm chart metadata")
		}
		if layer.Digest == "" {
			return "", ErrIncompatible
		}
		version = chart.Version
	}
	if version == "" || len(version) > 128 {
		return "", ErrIncompatible
	}
	return version, ctx.Err()
}

// CheckPlatform inspects only the pinned digest. A release tag can refer to
// several different builds over time, including incompatible ones.
func CheckPlatform(ctx context.Context, c instance.Config, registryAuth map[string][]byte) error {
	return checkPlatform(ctx, c, registryAuth, http.DefaultTransport)
}

func checkPlatform(ctx context.Context, c instance.Config, registryAuth map[string][]byte, transport http.RoundTripper) error {
	pin, r := c.Applications[coreapi.PlatformName], c.PullRegistry()
	var user string
	var token []byte
	if r.Credential != "" {
		var ok bool
		user, token, ok = coreapi.DecodeRegistryLogin(registryAuth[r.Credential], r.Host())
		if !ok {
			return errors.New("invalid platform Registry credential")
		}
		defer clear(token)
	}
	return verifyPlatform(ctx, r, pin, user, token, transport)
}

// VerifyPlatform checks the exact bundle before automatic platform publication.
func VerifyPlatform(ctx context.Context, r coreapi.Registry, pin coreapi.Application, user string, token []byte) error {
	return verifyPlatform(ctx, r, pin, user, token, http.DefaultTransport)
}

func verifyPlatform(ctx context.Context, r coreapi.Registry, pin coreapi.Application, user string, token []byte, transport http.RoundTripper) error {
	if !pin.ValidPlatform() {
		return errors.New("invalid Application/chomage pin")
	}
	repo, err := repository(r, pin.Package, user, token, transport)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	version, digest, err := inspectPlatform(ctx, repo, pin.Digest)
	switch {
	case errors.Is(err, ErrIncompatible):
		return err
	case err != nil:
		return failure(ctx, err, "read the pinned Chomage bundle")
	case digest == "":
		return fmt.Errorf("%w, expected a Flux OCI artifact", ErrIncompatible)
	case version != pin.Version:
		return fmt.Errorf("%w, the bundle version does not match spec.version", ErrIncompatible)
	}
	return ctx.Err()
}

func repository(r coreapi.Registry, pkg coreapi.Package, user string, token []byte, transport http.RoundTripper) (*remote.Repository, error) {
	if r.Credential != "" && (user == "" || len(token) == 0) {
		return nil, errors.New("missing registry credentials")
	}
	path, ok := r.Path(pkg)
	if !ok {
		return nil, errors.New("invalid package location")
	}
	repo, err := remote.NewRepository(path)
	if err != nil {
		return nil, errors.New("invalid OCI release repository")
	}
	client := &http.Client{
		Transport: pullTransport{host: r.Host(), scope: auth.ScopeRepository(repo.Reference.Repository, auth.ActionPull), base: transport},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("too many redirects")
			}
			if req.URL.Host != r.Host() {
				req.Header.Del("Authorization")
			}
			return nil
		},
	}
	repo.Client = &auth.Client{
		Client:     client,
		Credential: auth.StaticCredential(r.Host(), auth.Credential{Username: user, Password: string(token)}),
		Cache:      auth.NewCache(),
	}
	return repo, nil
}

func listStable(ctx context.Context, repo *remote.Repository) ([]semver.Version, error) {
	var tags []string
	err := repo.Tags(ctx, "", func(page []string) error {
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
		return nil, failure(ctx, err, "list tags in "+repo.Reference.String())
	}
	return candidates(tags), nil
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

// Resolve once, then fetch the manifest and all its content by digest.
func manifest(ctx context.Context, repo *remote.Repository, ref string) (oci.Manifest, string, error) {
	var m oci.Manifest
	desc, err := repo.Resolve(ctx, ref)
	if err != nil {
		return m, "", err
	}
	if coreapi.Digest(ref) && desc.Digest.String() != ref {
		return m, "", content.ErrMismatchedDigest
	}
	raw, err := fetch(ctx, repo.Manifests(), desc)
	if err != nil || desc.MediaType != oci.MediaTypeImageManifest {
		return m, "", err
	}
	if json.Unmarshal(raw, &m) != nil || m.SchemaVersion != 2 || !coreapi.Digest(m.Config.Digest.String()) || m.Config.Size < 0 {
		return m, "", errors.New("invalid OCI manifest")
	}
	return m, desc.Digest.String(), nil
}

func platformManifest(m oci.Manifest) bool {
	return m.Config.MediaType == "application/vnd.cncf.flux.config.v1+json" &&
		len(m.Layers) == 1 && m.Layers[0].MediaType == "application/vnd.cncf.flux.content.v1.tar+gzip"
}

func inspectPlatform(ctx context.Context, repo *remote.Repository, ref string) (string, string, error) {
	m, digest, err := manifest(ctx, repo, ref)
	if err != nil || digest == "" {
		return "", "", err
	}
	if !platformManifest(m) {
		return "", "", nil
	}
	layer, err := fetch(ctx, repo.Blobs(), m.Layers[0])
	if err != nil {
		return "", "", err
	}
	if err := checkBundle(layer); err != nil {
		return "", "", err
	}
	return m.Annotations[oci.AnnotationVersion], digest, nil
}

func fetch(ctx context.Context, source content.Fetcher, desc oci.Descriptor) ([]byte, error) {
	if !coreapi.Digest(desc.Digest.String()) || desc.Size < 0 || desc.Size > 4<<20 {
		return nil, errors.New("invalid release descriptor")
	}
	// Fetch by digest, checking the byte count and hash before parsing.
	return content.FetchAll(ctx, source, desc)
}
