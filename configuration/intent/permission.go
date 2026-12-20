package intent

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	rbacv1 "k8s.io/api/rbac/v1"
)

// Each editor client has its own workload boundary. ValidApplication limits
// the application name to 48 characters, so the result fits a DNS label.
const ClientPrefix = "chomage-app-"

func ClientNamespace(application string) string { return ClientPrefix + application }

// Permission delegates editor operations to one application. Bootstrap is
// the only writer of the corresponding Kubernetes role and binding.
type Permission struct {
	Application string           `yaml:"application"`
	Rules       []PermissionRule `yaml:"rules"`
}

// PolicyRule has JSON tags only. Preserve strict YAML field validation and
// exclude non-resource URLs, which cannot authorize editor operations.
type PermissionRule struct {
	APIGroups     []string `yaml:"apiGroups"`
	Resources     []string `yaml:"resources"`
	Verbs         []string `yaml:"verbs"`
	ResourceNames []string `yaml:"resourceNames,omitempty"`
}

func (c Config) permissionNames() []string { return slices.Sorted(maps.Keys(c.Permissions)) }

func (c Config) HasPermissions(application string) bool {
	for _, p := range c.Permissions {
		if p.Application == application {
			return true
		}
	}
	return false
}

func (c Config) validatePermissions() error {
	for _, name := range c.permissionNames() {
		p := c.Permissions[name]
		if _, ok := c.Applications[p.Application]; !Name(name) || !ok || BootstrapApplication(p.Application) {
			return fmt.Errorf("Permission %s must reference a declared ordinary Application", name)
		}
		if len(p.Rules) == 0 {
			return fmt.Errorf("Permission %s requires at least one rule", name)
		}
		for i, r := range p.Rules {
			if err := r.validate(); err != nil {
				return fmt.Errorf("Permission %s rule %d, %w", name, i+1, err)
			}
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

// EditorRules combines validated declarations in a stable order. Expand
// '*' before granting access so it never implicitly grants subresources.
func (c Config) EditorRules(application string) []rbacv1.PolicyRule {
	var rules []rbacv1.PolicyRule
	for _, name := range c.permissionNames() {
		p := c.Permissions[name]
		if p.Application != application {
			continue
		}
		for _, r := range p.Rules {
			rule := rbacv1.PolicyRule{APIGroups: slices.Clone(r.APIGroups), Resources: slices.Clone(r.Resources), Verbs: slices.Clone(r.Verbs), ResourceNames: slices.Clone(r.ResourceNames)}
			if slices.Contains(rule.Resources, "*") {
				rule.Resources = nil
				for _, kind := range ResourceKinds() {
					rule.Resources = append(rule.Resources, kind.Resource)
				}
			}
			rules = append(rules, rule)
		}
	}
	return rules
}
