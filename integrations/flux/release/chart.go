package release

import (
	"context"
	"encoding/json"
	"errors"

	oci "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/theking90000/chomage/applications/core/api"
	"oras.land/oras-go/v2/registry/remote"
)

type chartMetadata struct {
	Name    string `json:"name" yaml:"name"`
	Version string `json:"version" yaml:"version"`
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
