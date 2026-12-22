package intent

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/theking90000/chomage/applications/editor/api"
	"github.com/theking90000/chomage/configuration/catalog"
	"k8s.io/apimachinery/pkg/util/validation"
)

func (c Config) permissionNames() []string { return slices.Sorted(maps.Keys(c.Permissions)) }

func (c Config) validatePermissions() error {
	for _, name := range c.permissionNames() {
		p := c.Permissions[name]
		if _, ok := c.Applications[p.Application]; !Name(name) || !ok {
			return fmt.Errorf("Permission %s must reference a declared Application", name)
		}
		if c.Applications[p.Application].Namespace != IsolatedNamespace {
			return fmt.Errorf("Permission %s requires Application %s to use the isolated namespace", name, p.Application)
		}
		if err := ValidatePermissionWithCatalog(p, c.Catalog()); err != nil {
			return fmt.Errorf("Permission %s, %w", name, err)
		}
	}
	return nil
}

// ValidatePermission checks a single declaration. The caller verifies the referenced
// Application against the complete collection or the Kubernetes API.
func ValidatePermission(p editorapi.Permission) error {
	return ValidatePermissionWithCatalog(p, schemas)
}

// ValidateAdmittedPermission is for observing grants after admission has
// checked external names. Bootstrap always uses the complete catalog.
func ValidateAdmittedPermission(p editorapi.Permission) error {
	return validatePermission(p, schemas, true)
}

func ValidatePermissionWithCatalog(p editorapi.Permission, selected *catalog.Catalog) error {
	if selected == nil {
		return errors.New("missing resource catalog")
	}
	return validatePermission(p, selected, false)
}

func validatePermission(p editorapi.Permission, selected *catalog.Catalog, admitted bool) error {
	if !Name(p.Application) || len(p.Application) > 48 || p.Application == PlatformName {
		return errors.New("expected an ordinary Application name")
	}
	if len(p.Rules) == 0 {
		return errors.New("expected at least one rule")
	}
	for i, r := range p.Rules {
		if err := validatePermissionRule(r, selected, admitted); err != nil {
			return fmt.Errorf("rule %d, %w", i+1, err)
		}
	}
	return nil
}

// EditorSubresources lists the additional operations that protect fields of
// core declarations. They are never included in a wildcard read.
func EditorSubresources() []string {
	return []string{"keys/ciphertext", "applications/namespace", "applications/platform", "registries/platform", "registries/credential"}
}

func validatePermissionRule(r editorapi.PermissionRule, selected *catalog.Catalog, admitted bool) error {
	if len(r.APIGroups) != 1 {
		return errors.New("apiGroups must contain exactly one resource group")
	}
	group := r.APIGroups[0]
	resources := selected.GroupResources(group)
	external := catalog.ExternalGroup(group)
	if len(resources) == 0 && !(external && admitted) {
		return errors.New("unknown resource group")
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
		switch {
		case external:
			if len(validation.IsDNS1035Label(resource)) != 0 || !admitted && !slices.Contains(resources, resource) {
				return errors.New("use an explicit resource in the approved Application API group")
			}
		case group == CoreGroup && resource == "applicationapis" && write:
			return errors.New("ApplicationAPI changes require a reviewed local edit")
		case resource == "*":
			if write || len(r.Resources) != 1 {
				return errors.New("use '*' alone for base resource reads")
			}
		case resource == "keys/ciphertext":
			if group != CoreGroup || write || slices.Contains(r.Verbs, "list") {
				return errors.New("keys/ciphertext supports named get only in the core group")
			}
		case slices.Contains(EditorSubresources(), resource):
			if group != CoreGroup || read {
				return errors.New("namespace, platform and credential subresources require write verbs in the core group")
			}
		default:
			if !slices.Contains(resources, resource) {
				return errors.New("unknown resource in the specified API group")
			}
		}
	}
	return nil
}
