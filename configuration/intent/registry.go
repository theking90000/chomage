package intent

import (
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"
)

const DefaultRegistry = "ghcr.io/theking90000/chomage"

// Package names an OCI repository relative to one declared Registry.
type Package struct {
	Registry string `yaml:"registry"`
	Name     string `yaml:"name"`
}

var packagePath = regexp.MustCompile(`^[a-z0-9]+([.-][a-z0-9]+)*(/[a-z0-9]+([.-][a-z0-9]+)*)*$`)

func (p Package) Valid() bool {
	return Name(p.Registry) && len(p.Name) <= 255 && packagePath.MatchString(p.Name)
}

// Path joins only validated components. Tags and digests are separate fields.
func (r Registry) Path(p Package) (string, bool) {
	path := r.Repository + "/" + p.Name
	if !r.Valid() || !p.Valid() || !validImagePath(path) {
		return "", false
	}
	return path, true
}

func (c Config) PackagePath(p Package) (string, bool) {
	return c.Registries[p.Registry].Path(p)
}

// Repository is a registry host and path prefix, without a scheme, tag or digest.
type Registry struct {
	Repository string `yaml:"repository"`
	Credential string `yaml:"credential,omitempty"`
}

func (r Registry) Host() string {
	host, _, _ := strings.Cut(r.Repository, "/")
	return host
}

func (r Registry) Valid() bool {
	return validRepositoryPrefix(r.Repository) && (r.Credential == "" || Name(r.Credential))
}

// Bootstrap approves each Registry before its first use.
func (c Config) ChartRegistries() []string {
	return slices.Sorted(maps.Keys(c.Registries))
}

const (
	RegistryCredentialLabel = "chomage.dev/registry-credential"
	RegistryLabel           = "chomage.dev/registry"
	RegistryApprovals       = "chomage-registries"
)

// A public Registry has an explicit empty credential. Missing approval
// cannot silently downgrade an authenticated source to anonymous access.
func ApprovedRegistry(data map[string]string, name string, r Registry) bool {
	credential, present := data[name+".credential"]
	return present && r.Valid() && data[name] == r.Repository && credential == r.Credential
}

func ChartSecret(name string) string { return "chomage-registry-" + name }

func (c Config) PullRegistry() Registry {
	if app, ok := c.Applications[PlatformName]; ok {
		return c.Registries[app.Package.Registry]
	}
	return c.Registries[c.Registry]
}

// PutRegistryCredential updates the reference and appends its encrypted Key
// to the same YAML stream as one validated edit.
func (f Files) PutRegistryCredential(name string, r Registry, key Key) error {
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

func (c *Config) resolveRegistry(keys KeySet) error {
	for _, r := range c.Registries {
		if !r.Valid() {
			return errors.New("Registry needs a host and optional repository prefix without a scheme, tag or digest")
		}
		if r.Credential != "" && keys[r.Credential].Type != "registry" {
			return errors.New("Registry.credential must reference a registry Key")
		}
	}
	if c.Registry != "" {
		if _, ok := c.Registries[c.Registry]; !ok || c.Charts != "" {
			return errors.New("reference a declared Registry and omit charts")
		}
	}
	if registry := c.PullRegistry(); registry.Valid() {
		if c.Charts != "" {
			return errors.New("omit Cluster.spec.charts when using a platform package")
		}
		c.Charts = "oci://" + registry.Repository
	}
	return nil
}
