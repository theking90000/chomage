package intent

import (
	"maps"
	"slices"

	"github.com/theking90000/chomage/applications/core/api"
)

const DefaultRegistry = "ghcr.io/theking90000/chomage"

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
func (f Files) PutRegistryCredential(name string, r coreapi.Registry, key coreapi.Key) error {
	path, err := f.Lookup("Registry", name)
	if err != nil {
		return err
	}
	next := maps.Clone(f)
	if path == "" {
		path = f.unusedPath(name)
		if err := next.Put("Registry", name, path, r); err != nil {
			return err
		}
	} else if err := next.insertSpecField("Registry", name, "credential", r.Credential); err != nil {
		return err
	}
	next[path], err = appendKey(next[path], NewResource("Key", r.Credential, key))
	if err != nil {
		return err
	}
	if _, err := next.Draft(); err != nil {
		return err
	}
	f[path] = next[path]
	return nil
}
