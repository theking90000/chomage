package instance

import (
	"errors"
	"fmt"
	"maps"

	"go.yaml.in/yaml/v3"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/core/declarations"
	"github.com/theking90000/chomage/applications/editor/api"
	"github.com/theking90000/chomage/applications/networking/api"
	"github.com/theking90000/chomage/applications/updater/api"
	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/distribution"
)

var reader = resources.Reader{Catalog: distribution.Catalog(), ValidateYAML: validateYAML, Parent: parent}

func validateYAML(kind catalog.GroupKind, path []string, node *yaml.Node) error {
	switch kind.Group {
	case coreapi.Group:
		// Reject an unknown Cluster setting before interpreting its children
		// as typed values. The field name itself may contain sensitive input.
		if kind.Kind == "Cluster" && len(path) == 2 && path[0] == "spec" {
			if typ, _ := distribution.Catalog().FieldType(kind, path[1:]); typ == "" {
				return fmt.Errorf("line %d, unknown field in Cluster.spec", node.Line)
			}
		}
		return coreapi.ValidateYAML(kind.Kind, path, node)
	case updaterapi.Group:
		if kind.Kind == "UpdatePolicy" {
			return updaterapi.ValidateYAML(path, node)
		}
	}
	return nil
}

// Placement affects only new declarations. Use the same serialized spec for
// typed CLI edits and untyped editor requests. A blank parent name is reserved
// for the instance's single Cluster.
func parent(id resources.ResourceID, doc []byte) (resources.ResourceID, error) {
	if id == distribution.ID("Application", coreapi.PlatformName) {
		return distribution.ID("Cluster", ""), nil
	}
	switch id.GroupKind() {
	case catalog.GroupKind{Group: coreapi.Group, Kind: "ClusterMember"}:
		return reference(doc, "Machine", func(m coreapi.ClusterMember) string { return m.Machine })
	case catalog.GroupKind{Group: networkingapi.Group, Kind: "NetworkMember"}:
		return reference(doc, "Machine", func(m networkingapi.NetworkMember) string { return m.Machine })
	case catalog.GroupKind{Group: networkingapi.Group, Kind: "ClusterAccess"}:
		return reference(doc, "NetworkMember", func(a networkingapi.ClusterAccess) string { return a.NetworkMember })
	case catalog.GroupKind{Group: editorapi.Group, Kind: "Permission"}:
		return reference(doc, "Application", func(p editorapi.Permission) string { return p.Application })
	case catalog.GroupKind{Group: updaterapi.Group, Kind: "UpdatePolicy"}:
		return reference(doc, "Application", func(p updaterapi.UpdatePolicy) string {
			if len(p.Applications) == 1 {
				return p.Applications[0]
			}
			return ""
		})
	}
	return resources.ResourceID{}, nil
}

func reference[T any](doc []byte, kind string, name func(T) string) (resources.ResourceID, error) {
	var r resources.Resource[T]
	if yaml.Unmarshal(doc, &r) != nil {
		return resources.ResourceID{}, errors.New("invalid owner reference")
	}
	if n := name(r.Spec); n != "" {
		return distribution.ID(kind, n), nil
	}
	return resources.ResourceID{}, nil
}

func StageDeclaration(f resources.Files, id resources.ResourceID, spec any, related ...any) (string, error) {
	return reader.StageDeclaration(f, distribution.Catalog(), id, spec, related...)
}

func Declare(f resources.Files, kind, name string, spec any, related ...any) (string, error) {
	next := maps.Clone(f)
	path, err := StageDeclaration(next, distribution.ID(kind, name), spec, related...)
	if err != nil {
		return "", err
	}
	if _, err := Draft(next); err != nil {
		return "", err
	}
	f[path] = next[path]
	return path, nil
}

func SelectNetwork(f resources.Files, name string) error {
	return reader.InsertSpecField(f, distribution.ID("Cluster", ""), "network", name)
}

func Lookup(f resources.Files, kind, name string) (string, error) {
	return reader.Lookup(f, distribution.ID(kind, name))
}

func Put(f resources.Files, kind, name, preferred string, spec any) error {
	return reader.Put(f, distribution.ID(kind, name), preferred, spec)
}

func Keys(f resources.Files) (coreapi.KeySet, error) { return declarations.Keys(reader, f) }

func PutKeys(f resources.Files, keys coreapi.KeySet) error {
	return declarations.PutKeys(reader, f, keys)
}
