// Package editorapi defines the editor resource contracts.
package editorapi

// EditorGroup separates permission to edit Git from access to live objects.
const EditorGroup = "editor.chomage.dev"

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
