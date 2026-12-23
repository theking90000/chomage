package release

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"

	oci "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/theking90000/chomage/applications/core/api"
	"go.yaml.in/yaml/v3"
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

// ChartRequests reads package requests directly from the Helm config
// authenticated by a pinned OCI manifest. Never resolve a mutable tag here.
func ChartRequests(ctx context.Context, r coreapi.Registry, pin coreapi.Application, auth []byte) (map[string]string, [][]byte, error) {
	return chartRequests(ctx, r, pin, auth, http.DefaultTransport)
}

func chartRequests(ctx context.Context, r coreapi.Registry, pin coreapi.Application, auth []byte, transport http.RoundTripper) (map[string]string, [][]byte, error) {
	if !coreapi.Digest(pin.Digest) || pin.Namespace != coreapi.IsolatedNamespace || pin.Version == "" {
		return nil, nil, errors.New("expected a digest-pinned isolated Application")
	}
	var user string
	var token []byte
	if r.Credential != "" {
		var ok bool
		user, token, ok = coreapi.DecodeRegistryLogin(auth, r.Host())
		if !ok {
			return nil, nil, errors.New("invalid chart Registry credential")
		}
		defer clear(token)
	}
	repo, err := repository(r, pin.Package, user, token, transport)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	m, digest, err := manifest(ctx, repo, pin.Digest)
	if err != nil {
		return nil, nil, failure(ctx, err, "verify pinned chart manifest")
	}
	chart, layer, err := helmChart(ctx, repo, m)
	if err != nil {
		return nil, nil, failure(ctx, err, "verify pinned chart metadata")
	}
	if digest != pin.Digest || layer.Digest == "" || chart.Name != path.Base(pin.Package.Name) || chart.Version != pin.Version {
		return nil, nil, errors.New("expected Helm metadata matching the selected chart and version")
	}
	request, ok := chart.Annotations[UpstreamCRDs]
	if !ok {
		return chart.Annotations, nil, ctx.Err()
	}
	layerData, err := fetch(ctx, repo.Blobs(), layer)
	if err != nil {
		return nil, nil, failure(ctx, err, "verify pinned chart layer")
	}
	files, err := upstreamFiles(chart, request, layerData)
	if err != nil {
		return nil, nil, err
	}
	return chart.Annotations, files, ctx.Err()
}

const UpstreamCRDs = "chomage.dev/upstream-crds"

var upstreamPath = regexp.MustCompile(`^upstream/[a-zA-Z0-9][a-zA-Z0-9._-]*[.]yaml$`)

// Read only explicitly requested files from the digest-verified root chart.
// Never extract into the filesystem or interpret a subchart, template or hook.
func upstreamFiles(chart chartMetadata, request string, layer []byte) ([][]byte, error) {
	var paths []string
	if json.Unmarshal([]byte(request), &paths) != nil || len(paths) == 0 {
		return nil, errArchive
	}
	requested := map[string]int{}
	for i, name := range paths {
		if !upstreamPath.MatchString(name) {
			return nil, errArchive
		}
		requested[chart.Name+"/"+name] = i
	}
	raw, err := unpack(layer)
	if err != nil {
		return nil, errArchive
	}
	archive := tar.NewReader(bytes.NewReader(raw))
	remaining := int64(maxArchiveSize)
	files := make([][]byte, len(paths))
	metadata := false
	for {
		h, err := archive.Next()
		if err == io.EOF {
			break
		}
		if err != nil || !strings.HasPrefix(h.Name, chart.Name+"/") || path.Clean(h.Name) != strings.TrimSuffix(h.Name, "/") {
			return nil, errArchive
		}
		if h.Typeflag == tar.TypeDir {
			continue
		}
		remaining -= h.Size
		if h.Typeflag != tar.TypeReg || remaining < 0 {
			return nil, errArchive
		}
		if h.Name == chart.Name+"/Chart.yaml" {
			var embedded chartMetadata
			decoder := yaml.NewDecoder(archive)
			if metadata || decoder.Decode(&embedded) != nil || decoder.Decode(new(any)) != io.EOF ||
				embedded.Name != chart.Name || embedded.Version != chart.Version || embedded.Annotations[UpstreamCRDs] != request {
				return nil, errArchive
			}
			metadata = true
		}
		if i, ok := requested[h.Name]; ok {
			if files[i] != nil || h.Size == 0 {
				return nil, errArchive
			}
			files[i], err = io.ReadAll(archive)
			if err != nil {
				return nil, errArchive
			}
		}
	}
	if !metadata {
		return nil, errArchive
	}
	for _, file := range files {
		if file == nil {
			return nil, errArchive
		}
	}
	return files, nil
}
