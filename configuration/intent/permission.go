package intent

import (
	"errors"
	"fmt"
	"maps"
	"slices"
)

// Each application has its own workload boundary. ValidApplication limits
// the application name to 48 characters, so the result fits a DNS label.
const ApplicationAccount = "chomage-app"
const ApplicationPrefix = "chomage-app-"

func ApplicationNamespace(application string) string { return ApplicationPrefix + application }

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

func (c Config) permissionNames() []string { return slices.Sorted(maps.Keys(c.Permissions)) }

func (c Config) validatePermissions() error {
	for _, name := range c.permissionNames() {
		p := c.Permissions[name]
		if _, ok := c.Applications[p.Application]; !Name(name) || !ok {
			return fmt.Errorf("Permission %s must reference a declared Application", name)
		}
		if err := p.Validate(); err != nil {
			return fmt.Errorf("Permission %s, %w", name, err)
		}
	}
	return nil
}

// Validate checks a single declaration. The caller verifies the referenced
// Application against the complete collection or the Kubernetes API.
func (p Permission) Validate() error {
	if !Name(p.Application) || len(p.Application) > 48 || BootstrapApplication(p.Application) {
		return errors.New("expected an ordinary Application name")
	}
	if len(p.Rules) == 0 {
		return errors.New("expected at least one rule")
	}
	for i, r := range p.Rules {
		if err := r.validate(); err != nil {
			return fmt.Errorf("rule %d, %w", i+1, err)
		}
	}
	return nil
}

func (r PermissionRule) validate() error {
	if len(r.APIGroups) != 1 || r.APIGroups[0] != EditorGroup {
		return errors.New("apiGroups must contain only " + EditorGroup)
	}
	if len(r.Resources) == 0 || len(r.Verbs) == 0 {
		return errors.New("resources and verbs must both be nonempty")
	}
	if r.ResourceNames != nil {
		if len(r.ResourceNames) == 0 || slices.Contains(r.Verbs, "list") {
			return errors.New("resourceNames must be nonempty and cannot restrict a list request")
		}
		for _, name := range r.ResourceNames {
			if !Name(name) {
				return errors.New("resourceNames must contain only valid resource names")
			}
		}
	}
	read, write := false, false
	for _, verb := range r.Verbs {
		switch verb {
		case "get", "list":
			read = true
		case "create", "patch", "delete":
			write = true
		default:
			return errors.New("expected get, list, create, patch or delete")
		}
	}
	for _, resource := range r.Resources {
		switch resource {
		case "*":
			if write || len(r.Resources) != 1 {
				return errors.New("use '*' alone for base resource reads")
			}
		case "keys/ciphertext":
			if write || slices.Contains(r.Verbs, "list") {
				return errors.New("keys/ciphertext supports named get only")
			}
		case "applications/platform", "registries/platform", "registries/credential":
			if read {
				return errors.New("platform and credential subresources require write verbs")
			}
		default:
			if !slices.ContainsFunc(ResourceKinds(), func(k ResourceKind) bool { return k.Resource == resource }) {
				return errors.New("unknown editor resource")
			}
		}
	}
	return nil
}
