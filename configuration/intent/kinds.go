package intent

import (
	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/distribution"
)

const (
	CoreGroup       = "chomage.dev"
	NetworkingGroup = "networking.chomage.dev"
	EditorGroup     = "editor.chomage.dev"
	UpdaterGroup    = "updater.chomage.dev"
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
	var resources []string
	for _, d := range ResourceKinds() {
		if d.Group == group {
			resources = append(resources, d.Resource)
		}
	}
	return resources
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
