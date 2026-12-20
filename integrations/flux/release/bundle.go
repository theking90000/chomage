package release

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"path"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/flux/source"
)

const maxArchiveSize = 8 << 20

// Check the layout consumed by the platform Kustomization and its named
// installer Roles. This establishes structural compatibility, not a version
// matrix, publisher trust or the availability of the pinned child artifacts.
func compatible(layer []byte) (bool, error) {
	gz, err := gzip.NewReader(bytes.NewReader(layer))
	if err != nil {
		return false, err
	}
	defer gz.Close()
	raw, err := io.ReadAll(io.LimitReader(gz, maxArchiveSize+1))
	if err != nil {
		return false, err
	}
	if len(raw) > maxArchiveSize {
		return false, errors.New("release archive exceeds inspection limit")
	}
	return validResources(raw)
}

func validResources(raw []byte) (bool, error) {
	archive := tar.NewReader(bytes.NewReader(raw))
	seen := map[string]bool{}
	files := map[string]bool{}
	valid := true
	remaining := int64(maxArchiveSize)
	for {
		h, err := archive.Next()
		if err == io.EOF {
			return valid && len(seen) == 2*len(resources.PlatformComponents()), nil
		}
		if err != nil {
			return false, err
		}
		// Keep reading after a layout mismatch. A broken later entry must
		// still stop discovery, even when this version cannot be installed.
		if !valid {
			continue
		}
		if h.Typeflag == tar.TypeDir && path.Clean(h.Name) == "." {
			continue
		}
		name := strings.TrimPrefix(h.Name, "./")
		if h.Typeflag != tar.TypeReg || path.Base(name) != name || files[name] || (!strings.HasSuffix(name, ".yaml") && !strings.HasSuffix(name, ".yml")) {
			valid = false
			continue
		}
		files[name] = true
		// Bound sparse entries and isolate tar read errors from YAML errors.
		remaining -= h.Size
		if remaining < 0 {
			return false, errors.New("release entries exceed archive size")
		}
		data, err := io.ReadAll(archive)
		if err != nil {
			return false, err
		}
		valid = validDocuments(data, seen)
	}
}

func validDocuments(data []byte, seen map[string]bool) bool {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	for {
		var obj map[string]any
		if err := dec.Decode(&obj); err == io.EOF {
			return true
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
	components := resources.PlatformComponents()
	i := slices.IndexFunc(components, func(c resources.PlatformComponent) bool { return c.Name == name })
	if i < 0 || field(obj, "metadata", "namespace") != components[i].Namespace {
		return false
	}
	c := components[i]
	spec, _ := obj["spec"].(map[string]any)
	if !source.ReconciliationEnabled(spec) {
		return false
	}
	switch field(obj, "kind") {
	case "OCIRepository":
		return field(obj, "apiVersion") == "source.toolkit.fluxcd.io/v1" &&
			field(spec, "url") == "oci://${registry}/charts/"+c.Chart &&
			intent.Digest(field(spec, "ref", "digest")) &&
			field(spec, "layerSelector", "mediaType") == "application/vnd.cncf.helm.chart.content.v1.tar+gzip" &&
			field(spec, "layerSelector", "operation") == "copy"
	case "HelmRelease":
		if field(obj, "apiVersion") != "helm.toolkit.fluxcd.io/v2" ||
			field(spec, "releaseName") != name || field(spec, "serviceAccountName") != c.Installer ||
			!source.PlatformChartRef(spec, name, c.Namespace) {
			return false
		}
		if name == intent.CRDNamespace {
			// Flux defaults install.crds to Create. Skip cannot bootstrap the APIs.
			install, ok := spec["install"].(map[string]any)
			if _, present := spec["install"]; present && !ok {
				return false
			}
			policy, explicit := install["crds"]
			return !explicit || policy == "Create" || policy == "CreateReplace"
		}
		if field(spec, "values", "image", "repository") != "${registry}/images/"+c.Chart || !intent.Digest(field(spec, "values", "image", "digest")) {
			return false
		}
		switch name {
		case intent.OperatorName:
			return field(spec, "values", "workloadNamespace") == "${workloadNamespace}"
		case resources.Editor:
			return field(spec, "values", "binding") == "${binding}"
		}
	}
	return false
}
