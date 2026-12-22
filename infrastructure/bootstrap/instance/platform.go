package instance

import (
	"maps"
	"slices"

	"github.com/theking90000/chomage/applications/core/api"
)

func (c Config) ApplicationNames() []string { return slices.Sorted(maps.Keys(c.Applications)) }

func (c Config) PlatformRef() string { return coreapi.PlatformRef(c.Applications, c.Registries) }

func (c Config) DeliveryPrerequisites() error {
	return coreapi.DeliveryPrerequisites(c.Applications, c.Registries)
}
