package release

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/flux/source"
)

const maxArchiveSize = 8 << 20

// ErrIncompatible identifies a verified artifact this CLI cannot install.
// Incomplete reads and corrupt archives must not permit a fallback.
var ErrIncompatible = errors.New("bundle incompatible with this CLI")

// Check the layout consumed by the schema and component Kustomizations.
// Publisher trust and the availability of child artifacts are separate checks.
func checkBundle(layer []byte) error {
	raw, err := unpack(layer)
	if err != nil {
		return errArchive
	}
	return checkResources(raw)
}

func unpack(layer []byte) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(layer))
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	raw, err := io.ReadAll(io.LimitReader(gz, maxArchiveSize+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxArchiveSize {
		return nil, errors.New("release archive exceeds inspection limit")
	}
	return raw, nil
}

func checkResources(raw []byte) error {
	archive := tar.NewReader(bytes.NewReader(raw))
	layout := map[string]bool{"crds": true, "components": true}
	schemas := map[string][]byte{}
	seen := map[string]bool{}
	files := map[string]bool{}
	valid := true
	remaining := int64(maxArchiveSize)
	for {
		h, err := archive.Next()
		if err == io.EOF {
			if !valid {
				return fmt.Errorf("%w, unexpected layout or HelmRelease", ErrIncompatible)
			}
			var missing []string
			for _, c := range resources.PlatformComponents() {
				if !seen["HelmRelease/"+c.Name] {
					missing = append(missing, c.Name)
				}
			}
			if len(missing) > 0 {
				return fmt.Errorf("%w, missing HelmRelease %s", ErrIncompatible, strings.Join(missing, ", "))
			}
			if !validSchemas(schemas) {
				return fmt.Errorf("%w, unexpected resource definitions", ErrIncompatible)
			}
			return nil
		}
		if err != nil {
			return errArchive
		}
		// Keep reading after a layout mismatch. A broken later entry must
		// still stop discovery, even when this version cannot be installed.
		if !valid {
			continue
		}
		name := strings.TrimPrefix(h.Name, "./")
		if h.Typeflag == tar.TypeDir && (name == "" || name == "." || layout[strings.TrimSuffix(name, "/")]) {
			continue
		}
		dir := path.Dir(name)
		if h.Typeflag != tar.TypeReg || path.Clean(name) != name || !layout[dir] ||
			files[name] || strings.HasPrefix(path.Base(name), ".") || !strings.HasSuffix(name, ".yaml") {
			valid = false
			continue
		}
		files[name] = true
		// Bound sparse entries and isolate tar read errors from YAML errors.
		remaining -= h.Size
		if remaining < 0 {
			return errArchive
		}
		data, err := io.ReadAll(archive)
		if err != nil {
			return errArchive
		}
		if dir == "crds" {
			schemas[name] = data
		} else {
			valid = validComponents(data, seen)
		}
	}
}

func validComponents(data []byte, seen map[string]bool) bool {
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

// A candidate may refine its schema, but only the APIs in the CLI's
// catalog have installer and instance permissions.
func validSchemas(files map[string][]byte) bool {
	c, err := catalog.New(files)
	return err == nil && slices.Equal(c.Kinds(), intent.ResourceKinds())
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
	if field(obj, "kind") != "HelmRelease" || field(obj, "apiVersion") != "helm.toolkit.fluxcd.io/v2" || !c.ValidRelease(spec, coreapi.Registry{Repository: "${registry}"}) {
		return false
	}
	switch {
	case c.Chart == intent.OperatorPackage:
		return field(spec, "values", "workloadNamespace") == "${workloadNamespace}"
	case name == resources.Editor:
		return field(spec, "values", "binding") == "${binding}"
	}
	return true
}
