package editorapi

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/catalog"
	"k8s.io/apimachinery/pkg/util/validation"
)

func ValidatePermissions(permissions map[string]Permission, applications map[string]coreapi.Application, schemas *catalog.Catalog) error {
	for _, name := range slices.Sorted(maps.Keys(permissions)) {
		p := permissions[name]
		app, ok := applications[p.Application]
		if !coreapi.Name(name) || !ok {
			return fmt.Errorf("Permission %s must reference a declared Application", name)
		}
		if app.Namespace != coreapi.IsolatedNamespace {
			return fmt.Errorf("Permission %s requires Application %s to use the isolated namespace", name, p.Application)
		}
		if err := p.ValidateDeclaration(schemas); err != nil {
			return fmt.Errorf("Permission %s, %w", name, err)
		}
	}
	return nil
}

// ValidateDeclaration checks the rules an Application requests before its
// external APIs are available. The caller verifies the Application reference.
func (p Permission) ValidateDeclaration(schemas *catalog.Catalog) error {
	return p.validate(schemas, true)
}

// ValidateGrant requires every target to exist in the supplied catalog.
func (p Permission) ValidateGrant(selected *catalog.Catalog) error {
	return p.validate(selected, false)
}

func (p Permission) validate(selected *catalog.Catalog, deferred bool) error {
	if selected == nil {
		return errors.New("missing resource catalog")
	}
	if !coreapi.ApplicationName(p.Application) || p.Application == coreapi.PlatformName {
		return errors.New("expected an ordinary Application name")
	}
	if len(p.Rules) == 0 {
		return errors.New("expected at least one rule")
	}
	for i, r := range p.Rules {
		if err := validatePermissionRule(r, selected, deferred); err != nil {
			return fmt.Errorf("rule %d, %w", i+1, err)
		}
	}
	return nil
}

// Subresources lists the additional operations that protect fields of
// core declarations. They are never included in a wildcard read.
func Subresources() []string {
	return []string{"keys/ciphertext", "applications/namespace", "applications/platform", "registries/platform", "registries/credential"}
}

func validatePermissionRule(r PermissionRule, selected *catalog.Catalog, deferred bool) error {
	if len(r.APIGroups) != 1 {
		return errors.New("apiGroups must contain exactly one resource group")
	}
	group := r.APIGroups[0]
	resources := selected.GroupResources(group)
	external := catalog.ExternalGroup(group)
	if len(resources) == 0 && !(external && deferred) {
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
			if !coreapi.Name(name) {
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
			if len(validation.IsDNS1035Label(resource)) != 0 || !deferred && !slices.Contains(resources, resource) {
				return errors.New("use an explicit resource in the approved Application API group")
			}
		case resource == "*":
			if write || len(r.Resources) != 1 {
				return errors.New("use '*' alone for base resource reads")
			}
		case resource == "keys/ciphertext":
			if group != coreapi.Group || write || slices.Contains(r.Verbs, "list") {
				return errors.New("keys/ciphertext supports named get only in the core group")
			}
		case slices.Contains(Subresources(), resource):
			if group != coreapi.Group || read {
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
