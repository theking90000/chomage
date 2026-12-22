// Package editorapi defines the editor resource contracts.
package editorapi

import "strings"

const Group = "editor.chomage.dev"

// GitGroup is reserved for editor authorization. It grants no access to live resources.
const GitGroup = "git.chomage.dev"

// GitCatalog permits looking up a kind before its qualified resource name
// is known. No declaration can match this unqualified target.
const GitCatalog = "catalog"

// GitResource qualifies the plural while preserving Kubernetes subresource syntax.
func GitResource(group, resource string) string {
	name, suffix, subresource := strings.Cut(resource, "/")
	name += "." + group
	if subresource {
		name += "/" + suffix
	}
	return name
}

// Permission delegates editor operations to one application. Bootstrap is
// the only writer of the corresponding Kubernetes role and binding.
type Permission struct {
	Application string           `yaml:"application" json:"application"`
	Rules       []PermissionRule `yaml:"rules" json:"rules"`
}

// PolicyRule has JSON tags only. Preserve strict YAML field validation and
// exclude non-resource URLs, which cannot authorize editor operations.
type PermissionRule struct {
	APIGroups     []string `yaml:"apiGroups" json:"apiGroups"`
	Resources     []string `yaml:"resources" json:"resources"`
	Verbs         []string `yaml:"verbs" json:"verbs"`
	ResourceNames []string `yaml:"resourceNames,omitempty" json:"resourceNames,omitempty"`
}
