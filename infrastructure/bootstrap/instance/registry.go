package instance

import (
	"maps"
	"slices"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/distribution"
)

func (c Config) PackagePath(p coreapi.Package) (string, bool) {
	return c.Registries[p.Registry].Path(p)
}

// Bootstrap approves each Registry before its first use.
func (c Config) ChartRegistries() []string {
	return slices.Sorted(maps.Keys(c.Registries))
}

func (c Config) PullRegistry() coreapi.Registry {
	return c.Registries[c.Applications[coreapi.PlatformName].Package.Registry]
}

// PutRegistryCredential updates the reference and appends its encrypted Key
// to the same YAML stream as one validated edit.
func PutRegistryCredential(f resources.Files, name string, r coreapi.Registry, key coreapi.Key) error {
	path, err := reader.Lookup(f, distribution.ID("Registry", name))
	if err != nil {
		return err
	}
	next := maps.Clone(f)
	if path == "" {
		path = f.UnusedPath(name)
		if err := reader.Put(next, distribution.ID("Registry", name), path, r); err != nil {
			return err
		}
	} else if err := reader.InsertSpecField(next, distribution.ID("Registry", name), "credential", r.Credential); err != nil {
		return err
	}
	data, err := resources.Encode(distribution.NewResource("Key", r.Credential, key))
	if err != nil {
		return err
	}
	next[path] = slices.Concat(next[path], resources.DocumentSeparator(next[path]), data)
	if _, err := Draft(next); err != nil {
		return err
	}
	f[path] = next[path]
	return nil
}
