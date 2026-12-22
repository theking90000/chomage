package distribution

import (
	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/configuration/resources"
)

// A partial set of schemas would change what the distribution can authorize.
var schemas = func() *catalog.Catalog {
	c, err := catalog.New(Schemas())
	if err != nil {
		panic(err)
	}
	return c
}()

func Catalog() *catalog.Catalog { return schemas }

// Group resolves only unambiguous kinds in the distribution. Third-party
// declarations always supply the group explicitly.
func Group(kind string) string      { return schemas.UniqueKind(kind).Group }
func APIVersion(kind string) string { return schemas.UniqueKind(kind).APIVersion() }

func ResourceName(group, kind string) string {
	return schemas.Lookup(catalog.GroupKind{Group: group, Kind: kind}).Resource
}

func ID(kind, name string) resources.ResourceID {
	return resources.ResourceID{Group: Group(kind), Kind: kind, Name: name}
}

func NewResource[T any](kind, name string, spec T) resources.Resource[T] {
	return resources.Resource[T]{APIVersion: APIVersion(kind), Kind: kind, Metadata: resources.Metadata{Name: name}, Spec: spec}
}
