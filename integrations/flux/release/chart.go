package release

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/blang/semver/v4"
	oci "github.com/opencontainers/image-spec/specs-go/v1"
	"go.yaml.in/yaml/v3"
	"oras.land/oras-go/v2/registry/remote"

	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/configuration/intent"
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
			if layer.Digest != "" || !intent.Digest(d.Digest.String()) || d.Size <= 0 {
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

// ChartAPI reads an ordinary Application's chart for a reviewed Git edit.
// An existing pin takes precedence over the tag, just as it does in Flux.
func ChartAPI(ctx context.Context, r intent.Registry, app intent.Application, user string, token []byte) (intent.ApplicationAPI, error) {
	return chartAPI(ctx, r, app, user, token, http.DefaultTransport)
}

func chartAPI(ctx context.Context, r intent.Registry, app intent.Application, user string, token []byte, transport http.RoundTripper) (intent.ApplicationAPI, error) {
	var none intent.ApplicationAPI
	version, err := semver.Parse(app.Version)
	if err != nil || len(version.Build) != 0 || len(app.Version) > 128 || app.Digest != "" && !intent.Digest(app.Digest) {
		return none, errors.New("invalid Application version or digest")
	}
	if r.Credential == "" {
		user, token = "", nil
	} else if user == "" || len(token) == 0 {
		return none, errors.New("expected the declared registry login")
	}
	repo, err := repository(r, app.Package, user, token, transport)
	if err != nil {
		return none, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	ref := app.Digest
	if ref == "" {
		ref = app.Version
	}
	m, digest, err := manifest(ctx, repo, ref)
	if err != nil {
		return none, failure(ctx, err, "verify chart manifest")
	}
	chart, layer, err := helmChart(ctx, repo, m)
	if err != nil {
		return none, failure(ctx, err, "verify chart metadata")
	}
	if layer.Digest == "" || chart.Name != path.Base(app.Package.Name) || chart.Version != app.Version {
		return none, errors.New("expected a Helm chart matching the selected package and version")
	}
	data, err := fetch(ctx, repo.Blobs(), layer)
	if err != nil {
		return none, failure(ctx, err, "verify chart content")
	}
	definitions, err := chartDefinitions(chart, data)
	if err != nil {
		return none, err
	}
	return intent.ApplicationAPI{Repository: repo.Reference.String(), Digest: digest, Definitions: definitions}, nil
}

// Never extract files to disk, render templates or import a dependency's CRDs.
func chartDefinitions(chart chartMetadata, layer []byte) ([]string, error) {
	data, err := unpack(layer)
	if err != nil {
		return nil, errArchive
	}
	archive := tar.NewReader(bytes.NewReader(data))
	files := map[string][]byte{}
	seen := map[string]bool{}
	root := chart.Name + "/"
	var metadata chartMetadata
	remaining := int64(maxArchiveSize)
	budget := int64(intent.MaxDocument)
	for {
		h, err := archive.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, errArchive
		}
		name := strings.TrimSuffix(h.Name, "/")
		if !fs.ValidPath(name) || strings.Contains(name, "\\") || seen[name] ||
			!strings.HasPrefix(name, root) && !(name == chart.Name && h.Typeflag == tar.TypeDir) {
			return nil, errArchive
		}
		seen[name] = true
		if h.Typeflag == tar.TypeDir {
			continue
		}
		remaining -= h.Size
		if h.Typeflag != tar.TypeReg || name != h.Name || remaining < 0 {
			return nil, errArchive
		}
		switch {
		case name == root+"Chart.yaml":
			raw, err := io.ReadAll(archive)
			if err != nil || yaml.Unmarshal(raw, &metadata) != nil || metadata != chart {
				return nil, errors.New("chart archive disagrees with OCI metadata")
			}
		case strings.HasPrefix(name, root+"crds/"):
			if path.Dir(name) != root+"crds" || !strings.HasSuffix(name, ".yaml") || strings.HasPrefix(path.Base(name), ".") {
				return nil, errors.New("expected one CRD per crds/*.yaml file")
			}
			budget -= h.Size
			if budget < 0 {
				return nil, errors.New("chart definitions exceed the document size limit")
			}
			files[name], err = io.ReadAll(archive)
			if err != nil {
				return nil, errArchive
			}
		}
	}
	if metadata != chart || len(files) == 0 {
		return nil, errors.New("expected Chart.yaml and at least one CRD under crds/*.yaml")
	}
	if _, err := catalog.New(files); err != nil {
		return nil, errors.New("chart contains invalid or conflicting CRDs")
	}
	var definitions []string
	for _, name := range slices.Sorted(maps.Keys(files)) {
		definitions = append(definitions, string(files[name]))
	}
	return definitions, nil
}
