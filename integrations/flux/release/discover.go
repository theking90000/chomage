// Package release selects exact OCI pins for the CLI and the cluster updater.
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
	"github.com/theking90000/chomage/applications/updater/api"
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
	return selectArtifact(ctx, r, coreapi.Application{Package: pkg}, updaterapi.UpdateTrack{Semver: "stable"}, true, user, token, transport)
}

// Select returns the highest eligible stable release or the current target of a
// moving tag. Only the version and manifest digest can change.
func Select(ctx context.Context, r coreapi.Registry, current coreapi.Application, track updaterapi.UpdateTrack, platform bool, user string, token []byte) (coreapi.Application, error) {
	if current.Version == "" || (r.Credential != "" && (user == "" || len(token) == 0)) {
		return coreapi.Application{}, errors.New("expected a declared version and approved registry access")
	}
	return selectArtifact(ctx, r, current, track, platform, user, token, http.DefaultTransport)
}

// CheckPlatform inspects only the pinned digest. A release tag can refer to
// several different builds over time, including incompatible ones.
func CheckPlatform(ctx context.Context, c instance.Config, registryAuth map[string][]byte) error {
	return checkPlatform(ctx, c, registryAuth, http.DefaultTransport)
}

func checkPlatform(ctx context.Context, c instance.Config, registryAuth map[string][]byte, transport http.RoundTripper) error {
	pin, r := c.Applications[coreapi.PlatformName], c.PullRegistry()
	if !pin.ValidPlatform() {
		return errors.New("invalid Application/chomage pin")
	}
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
	repo, err := repository(r, pin.Package, user, token, transport)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	version, digest, err := inspect(ctx, repo, pin.Digest, true)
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

func selectArtifact(ctx context.Context, r coreapi.Registry, current coreapi.Application, track updaterapi.UpdateTrack, platform bool, user string, token []byte, transport http.RoundTripper) (coreapi.Application, error) {
	var none coreapi.Application
	if err := track.Validate(); err != nil {
		return none, err
	}
	repo, err := repository(r, current.Package, user, token, transport)
	if err != nil {
		return none, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	var installed semver.Version
	if current.Version != "" {
		installed, err = semver.Parse(current.Version)
		if err != nil {
			return none, errors.New("invalid current package version")
		}
	}
	refs := []string{track.Tag}
	if track.Tag == "" {
		constraint, err := track.Range(installed)
		if err != nil {
			return none, err
		}
		versions, err := listStable(ctx, repo)
		if err != nil {
			return none, err
		}
		refs = nil
		for _, v := range versions {
			if v.LT(installed) {
				break
			}
			if constraint(v) {
				refs = append(refs, v.String())
			}
		}
	}
	for _, ref := range refs {
		version, digest, err := inspect(ctx, repo, ref, platform)
		if err != nil && !errors.Is(err, ErrIncompatible) {
			return none, failure(ctx, err, "verify release "+ref+" in "+repo.Reference.String())
		}
		if digest == "" {
			if track.Tag != "" {
				return none, errors.New("tag points to an incompatible package")
			}
			continue
		}
		if len(version) > 128 || track.Tag == "" && ref != version {
			return none, errors.New("inconsistent package version")
		}
		candidate, err := semver.Parse(version)
		if err != nil || len(candidate.Build) > 0 {
			return none, errors.New("missing or inconsistent package version")
		}
		if candidate.LT(installed) {
			return none, errors.New("tag would downgrade the package")
		}
		if track.Tag == "" && current.Version == version && current.Digest != "" && current.Digest != digest {
			return none, errors.New("stable version changed digest")
		}
		current.Version, current.Digest = version, digest
		return current, ctx.Err()
	}
	if current.Version != "" {
		return current, ctx.Err()
	}
	return none, errors.New("no compatible stable Chomage release found in " + repo.Reference.String())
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

// Only a verified, incompatible artifact allows trying the next tag.
func inspect(ctx context.Context, repo *remote.Repository, ref string, platform bool) (string, string, error) {
	m, digest, err := manifest(ctx, repo, ref)
	if err != nil || digest == "" {
		return "", "", err
	}
	if !platform {
		chart, layer, err := helmChart(ctx, repo, m)
		if err != nil || layer.Digest == "" {
			return "", "", err
		}
		return chart.Version, digest, nil
	}
	if m.Config.MediaType != "application/vnd.cncf.flux.config.v1+json" ||
		len(m.Layers) != 1 || m.Layers[0].MediaType != "application/vnd.cncf.flux.content.v1.tar+gzip" {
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
