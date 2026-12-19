package release

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"path"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/theking90000/chomage/configuration/intent"
)

// Check the layout consumed by the platform Kustomization and its named
// installer Roles. This establishes structural compatibility, not a version
// matrix, publisher trust or the availability of the pinned child artifacts.
func compatible(layer []byte) (bool, error) {
	gz, err := gzip.NewReader(bytes.NewReader(layer))
	if err != nil {
		return false, err
	}
	defer gz.Close()
	const limit = 8 << 20
	raw, err := io.ReadAll(io.LimitReader(gz, limit+1))
	if err != nil {
		return false, err
	}
	if len(raw) > limit {
		return false, errors.New("release archive exceeds inspection limit")
	}
	return validResources(raw), nil
}

func validResources(raw []byte) bool {
	archive := tar.NewReader(bytes.NewReader(raw))
	seen := map[string]bool{}
	files := map[string]bool{}
	for {
		h, err := archive.Next()
		if err == io.EOF {
			return len(seen) == 4
		}
		if err != nil {
			return false
		}
		if h.Typeflag == tar.TypeDir && path.Clean(h.Name) == "." {
			continue
		}
		name := strings.TrimPrefix(h.Name, "./")
		if h.Typeflag != tar.TypeReg || path.Base(name) != name || files[name] || (!strings.HasSuffix(name, ".yaml") && !strings.HasSuffix(name, ".yml")) {
			return false
		}
		files[name] = true
		dec := yaml.NewDecoder(archive)
		for {
			var obj map[string]any
			if err := dec.Decode(&obj); err == io.EOF {
				break
			} else if err != nil {
				return false
			}
			id := field(obj, "kind") + "/" + field(obj, "metadata", "name")
			if seen[id] || !component(obj) {
				return false
			}
			seen[id] = true
		}
	}
}

func field(obj map[string]any, keys ...string) string {
	var v any = obj
	for _, key := range keys {
		m, _ := v.(map[string]any)
		v = m[key]
	}
	s, _ := v.(string)
	return s
}

func component(obj map[string]any) bool {
	name := field(obj, "metadata", "name")
	namespace, chart := intent.CRDNamespace, intent.CRDNamespace
	switch name {
	case intent.OperatorName:
		namespace, chart = intent.OperatorNamespace, intent.OperatorPackage
	case intent.CRDNamespace:
	default:
		return false
	}
	if field(obj, "metadata", "namespace") != namespace {
		return false
	}
	spec, _ := obj["spec"].(map[string]any)
	switch field(obj, "kind") {
	case "OCIRepository":
		return field(obj, "apiVersion") == "source.toolkit.fluxcd.io/v1" &&
			field(spec, "url") == "oci://${registry}/charts/"+chart &&
			intent.Digest(field(spec, "ref", "digest")) &&
			field(spec, "layerSelector", "mediaType") == "application/vnd.cncf.helm.chart.content.v1.tar+gzip" &&
			field(spec, "layerSelector", "operation") == "copy"
	case "HelmRelease":
		if field(obj, "apiVersion") != "helm.toolkit.fluxcd.io/v2" ||
			field(spec, "releaseName") != name || field(spec, "serviceAccountName") != name+"-install" ||
			field(spec, "chartRef", "kind") != "OCIRepository" || field(spec, "chartRef", "name") != name {
			return false
		}
		return name != intent.OperatorName || (field(spec, "values", "image", "repository") == "${registry}/images/operator" &&
			intent.Digest(field(spec, "values", "image", "digest")) && field(spec, "values", "workloadNamespace") == "${workloadNamespace}")
	}
	return false
}
