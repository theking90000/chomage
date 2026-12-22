package intent

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/editor/api"
	"github.com/theking90000/chomage/applications/networking/api"
	"github.com/theking90000/chomage/applications/updater/api"
	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/distribution"
)

const (
	CoreGroup       = coreapi.Group
	NetworkingGroup = networkingapi.Group
	EditorGroup     = editorapi.Group
	UpdaterGroup    = updaterapi.Group
)

type ResourceKind = catalog.ResourceKind
type GroupKind catalog.GroupKind

// Invalid embedded schemas are a distribution build error. Never proceed
// with partial knowledge of what the editor or bootstrap may authorize.
var schemas = func() *catalog.Catalog {
	c, err := catalog.New(distribution.Schemas())
	if err != nil {
		panic(err)
	}
	return c
}()

func ResourceKinds() []ResourceKind { return schemas.Kinds() }

func DistributionCatalog() *catalog.Catalog { return schemas }

// ExternalKinds reports the exact versions requested in Git. Resource plurals
// and authority to use them can only come from observed definitions.
func (c Config) ExternalKinds() []ResourceKind {
	var kinds []ResourceKind
	seen := map[ResourceKind]bool{}
	for _, doc := range c.untyped {
		group, version, _ := strings.Cut(doc.APIVersion, "/")
		k := ResourceKind{Group: group, Version: version, Kind: doc.Kind}
		if catalog.ExternalGroup(group) && !seen[k] {
			seen[k] = true
			kinds = append(kinds, k)
		}
	}
	slices.SortFunc(kinds, func(a, b ResourceKind) int {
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
func (c Config) ValidateExternalEdits(selected *catalog.Catalog, edited map[ResourceID]bool) error {
	if selected == nil {
		return errors.New("missing resource catalog")
	}
	for _, doc := range c.untyped {
		id := doc.ID()
		if !catalog.ExternalGroup(id.Group) || edited != nil && !edited[id] {
			continue
		}
		gk := catalog.GroupKind(id.GroupKind())
		if selected.Lookup(gk).APIVersion() != doc.APIVersion {
			return fmt.Errorf("missing schema for %s %s", doc.APIVersion, doc.Kind)
		}
		if err := selected.ValidateSpec(gk, doc.Spec); err != nil {
			return fmt.Errorf("%s %s/%s, %w", doc.APIVersion, doc.Kind, id.Name, err)
		}
	}
	for _, name := range c.permissionNames() {
		if edited != nil && !edited[ID("Permission", name)] {
			continue
		}
		if err := c.Permissions[name].ValidateGrant(selected); err != nil {
			return fmt.Errorf("Permission %s, %w", name, err)
		}
	}
	return nil
}

func (id GroupKind) APIVersion() string {
	return schemas.Lookup(catalog.GroupKind(id)).APIVersion()
}

// Group is a convenience for unambiguous built-in kinds. Never infer a
// group for external requests or choose between two owners by list order.
func Group(kind string) string {
	group := ""
	for _, d := range ResourceKinds() {
		if d.Kind == kind {
			if group != "" {
				return ""
			}
			group = d.Group
		}
	}
	return group
}

func APIVersion(kind string) string {
	return (GroupKind{Group(kind), kind}).APIVersion()
}

func GroupResources(group string) []string {
	return schemas.GroupResources(group)
}

func ResourceName(group, kind string) string {
	return schemas.Lookup(catalog.GroupKind{Group: group, Kind: kind}).Resource
}

// ResourceID identifies a declaration independently of file layout and API version.
type ResourceID struct {
	Group string `json:"group"`
	Kind  string `json:"kind"`
	Name  string `json:"name"`
}

func (id ResourceID) GroupKind() GroupKind {
	return GroupKind{id.Group, id.Kind}
}

// ID constructs the identity of a built-in resource.
func ID(kind, name string) ResourceID {
	return ResourceID{Group(kind), kind, name}
}
