package coreapi

import (
	"fmt"
	"regexp"
	"slices"

	"go.yaml.in/yaml/v3"
)

const Group = "chomage.dev"

var (
	nameRE    = regexp.MustCompile(`^[a-z]([a-z0-9-]{0,61}[a-z0-9])?$`)
	versionRE = regexp.MustCompile(`^v[1-9][0-9]{0,3}\.(0|[1-9][0-9]{0,3})\.(0|[1-9][0-9]{0,3})$`)
	digestRE  = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
	uuidRE    = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
)

func Version(s string) bool            { return versionRE.MatchString(s) }
func Name(s string) bool               { return nameRE.MatchString(s) }
func ApplicationName(name string) bool { return Name(name) && len(name) <= 48 }
func UUID(s string) bool {
	return uuidRE.MatchString(s) && s != "00000000-0000-0000-0000-000000000000" && s != "ffffffff-ffff-ffff-ffff-ffffffffffff"
}
func Digest(s string) bool { return digestRE.MatchString(s) }

// ValidateYAML checks references before the YAML decoder can coerce values.
// Boolean fields are checked against the CRD by the loader.
func ValidateYAML(kind string, path []string, node *yaml.Node) error {
	switch kind {
	case "Cluster":
		if node.Kind == yaml.MappingNode && slices.Equal(path, []string{"spec", "operator"}) {
			for i := 0; i < len(node.Content); i += 2 {
				key := node.Content[i]
				if key.Tag == "!!str" && key.Value != "selfUpdate" {
					return fmt.Errorf("line %d, unknown field in spec.operator, expected spec.operator.selfUpdate", key.Line)
				}
			}
		}
	case "Application":
		if !slices.Equal(path, []string{"spec", "values", "machine"}) {
			return nil
		}
	default:
		return nil
	}
	if node.Kind == yaml.ScalarNode && node.Tag != "!!str" {
		return fmt.Errorf("line %d, expected a string", node.Line)
	}
	return nil
}
