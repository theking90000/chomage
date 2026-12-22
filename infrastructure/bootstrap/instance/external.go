package instance

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/distribution"
)

// ExternalKinds reports the exact versions requested in Git. Resource plurals
// and authority to use them can only come from observed definitions.
func (c Config) ExternalKinds() []catalog.ResourceKind {
	var kinds []catalog.ResourceKind
	seen := map[catalog.ResourceKind]bool{}
	for _, doc := range c.untyped {
		group, version, _ := strings.Cut(doc.APIVersion, "/")
		k := catalog.ResourceKind{Group: group, Version: version, Kind: doc.Kind}
		if catalog.ExternalGroup(group) && !seen[k] {
			seen[k] = true
			kinds = append(kinds, k)
		}
	}
	slices.SortFunc(kinds, func(a, b catalog.ResourceKind) int {
		return strings.Compare(a.APIVersion()+"/"+a.Kind, b.APIVersion()+"/"+b.Kind)
	})
	return kinds
}

// ValidateExternal requires a matching schema for every external declaration
// and verifies all editor grant targets against the same selection.
func (c Config) ValidateExternal(selected *catalog.Catalog) error {
	return c.ValidateExternalEdits(selected, nil)
}

// ValidateExternalEdits limits schema checks to the edited identities. A
// pending API must not prevent unrelated transactions. Nil selects all.
func (c Config) ValidateExternalEdits(selected *catalog.Catalog, edited map[resources.ResourceID]bool) error {
	if selected == nil {
		return errors.New("missing resource catalog")
	}
	for _, doc := range c.untyped {
		id := doc.ID()
		if !catalog.ExternalGroup(id.Group) || edited != nil && !edited[id] {
			continue
		}
		gk := id.GroupKind()
		if selected.Lookup(gk).APIVersion() != doc.APIVersion {
			return fmt.Errorf("missing schema for %s %s", doc.APIVersion, doc.Kind)
		}
		if err := selected.ValidateSpec(gk, doc.Spec); err != nil {
			return fmt.Errorf("%s %s/%s, %w", doc.APIVersion, doc.Kind, id.Name, err)
		}
	}
	for _, name := range c.permissionNames() {
		if edited != nil && !edited[distribution.ID("Permission", name)] {
			continue
		}
		if err := c.Permissions[name].ValidateGrant(selected); err != nil {
			return fmt.Errorf("Permission %s, %w", name, err)
		}
	}
	return nil
}
