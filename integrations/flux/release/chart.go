package release

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"time"

	oci "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/theking90000/chomage/applications/core/api"
	"oras.land/oras-go/v2/registry/remote"
)

type chartMetadata struct {
	Annotations map[string]string `json:"annotations" yaml:"annotations"`
	Name        string            `json:"name" yaml:"name"`
	Version     string            `json:"version" yaml:"version"`
}

// Helm can include a provenance layer. Only one chart layer may supply the API.
func helmChart(ctx context.Context, repo *remote.Repository, m oci.Manifest) (chartMetadata, oci.Descriptor, error) {
	var chart chartMetadata
	var layer oci.Descriptor
	if m.Config.MediaType != "application/vnd.cncf.helm.config.v1+json" {
		return chart, layer, nil
	}
	for _, d := range m.Layers {
		if d.MediaType == "application/vnd.cncf.helm.chart.content.v1.tar+gzip" {
			if layer.Digest != "" || !coreapi.Digest(d.Digest.String()) || d.Size <= 0 {
				return chart, layer, errors.New("invalid or ambiguous Helm chart layer")
			}
			layer = d
		}
	}
	if layer.Digest == "" {
		return chart, layer, nil
	}
	raw, err := fetch(ctx, repo.Blobs(), m.Config)
	if err != nil {
		return chart, layer, err
	}
	err = json.Unmarshal(raw, &chart)
	return chart, layer, err
}

// ChartAnnotations reads package requests directly from the Helm config
// authenticated by a pinned OCI manifest. Never resolve a mutable tag here.
func ChartAnnotations(ctx context.Context, r coreapi.Registry, pin coreapi.Application, auth []byte) (map[string]string, error) {
	return chartAnnotations(ctx, r, pin, auth, http.DefaultTransport)
}

func chartAnnotations(ctx context.Context, r coreapi.Registry, pin coreapi.Application, auth []byte, transport http.RoundTripper) (map[string]string, error) {
	if !coreapi.Digest(pin.Digest) || pin.Namespace != coreapi.IsolatedNamespace || pin.Version == "" {
		return nil, errors.New("expected a digest-pinned isolated Application")
	}
	var user string
	var token []byte
	if r.Credential != "" {
		var ok bool
		user, token, ok = coreapi.DecodeRegistryLogin(auth, r.Host())
		if !ok {
			return nil, errors.New("invalid chart Registry credential")
		}
		defer clear(token)
	}
	repo, err := repository(r, pin.Package, user, token, transport)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	m, digest, err := manifest(ctx, repo, pin.Digest)
	if err != nil {
		return nil, failure(ctx, err, "verify pinned chart manifest")
	}
	chart, layer, err := helmChart(ctx, repo, m)
	if err != nil {
		return nil, failure(ctx, err, "verify pinned chart metadata")
	}
	if digest != pin.Digest || layer.Digest == "" || chart.Name != path.Base(pin.Package.Name) || chart.Version != pin.Version {
		return nil, errors.New("expected Helm metadata matching the selected chart and version")
	}
	return chart.Annotations, ctx.Err()
}
