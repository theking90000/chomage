package intent

import (
	"errors"
	"fmt"
	"slices"

	"github.com/theking90000/chomage/configuration/catalog"
)

// ApplicationAPI records the definitions approved for the pinned chart of
// the Application with the same name. The checkout is sufficient for recovery.
type ApplicationAPI struct {
	Controller  bool     `yaml:"controller,omitempty"`
	Repository  string   `yaml:"repository"`
	Digest      string   `yaml:"digest"`
	Definitions []string `yaml:"definitions"`
}

func ApplicationCatalog(apis map[string]ApplicationAPI) (*catalog.Catalog, error) {
	if len(apis) == 0 {
		return schemas, nil
	}
	owners := make(map[string][]string, len(apis))
	count := 0
	for name, api := range apis {
		count += len(api.Definitions)
		if !Name(name) || name == PlatformName || len(api.Definitions) == 0 || count > 32 {
			return nil, errors.New("expected ordinary Application owners and at most 32 external definitions per instance")
		}
		for _, raw := range api.Definitions {
			if len(raw) > 256<<10 {
				return nil, fmt.Errorf("ApplicationAPI %s, definition exceeds 256 KiB", name)
			}
		}
		owners[name] = api.Definitions
	}
	return schemas.Extend(owners)
}

// A Config can be copied and edited before Split. Reuse its parsed schemas
// only while the owner names and definition strings still match.
func (c Config) selectedCatalog() (*catalog.Catalog, error) {
	if c.catalog == nil || len(c.ApplicationAPIs) != len(c.definitions) {
		return ApplicationCatalog(c.ApplicationAPIs)
	}
	for name, api := range c.ApplicationAPIs {
		if original, ok := c.definitions[name]; !ok || !slices.Equal(original, api.Definitions) {
			return ApplicationCatalog(c.ApplicationAPIs)
		}
	}
	return c.catalog, nil
}

// Catalog is the resource catalog of a validated configuration.
func (c Config) Catalog() *catalog.Catalog {
	selected, _ := c.selectedCatalog()
	return selected
}

func (c Config) validateApplicationAPIs() error {
	for name, api := range c.ApplicationAPIs {
		app, ok := c.Applications[name]
		if api.Controller && app.Namespace != IsolatedNamespace {
			return fmt.Errorf("ApplicationAPI %s, controller access requires an isolated Application", name)
		}
		path, valid := c.PackagePath(app.Package)
		if !ok || !valid || path != api.Repository || !Digest(api.Digest) || api.Digest != app.Digest {
			return fmt.Errorf("ApplicationAPI %s requires the matching Application repository and pinned digest", name)
		}
	}
	_, err := c.selectedCatalog()
	return err
}

// Collect the complete stream before resolving API versions. Definitions
// and their consumers may appear in any order, including in the same file.
func (f Files) collection() ([]location, Config, error) {
	rr, err := f.documents()
	if err != nil {
		return nil, Config{}, err
	}
	var c Config
	for _, r := range rr {
		if r.doc.ID().GroupKind() == (GroupKind{CoreGroup, "ApplicationAPI"}) {
			if err := decodeNamed(r, &c.ApplicationAPIs); err != nil {
				return nil, Config{}, err
			}
		}
	}
	selected, err := ApplicationCatalog(c.ApplicationAPIs)
	if err != nil {
		return nil, Config{}, err
	}
	if selected != schemas {
		c.catalog = selected
		c.definitions = make(map[string][]string, len(c.ApplicationAPIs))
		for name, api := range c.ApplicationAPIs {
			c.definitions[name] = slices.Clone(api.Definitions)
		}
	}
	for _, r := range rr {
		id := r.doc.ID()
		want := selected.Lookup(catalog.GroupKind(id.GroupKind())).APIVersion()
		if r.doc.APIVersion != want {
			if want == "" {
				want = APIVersion(id.Kind)
			}
			if want != "" {
				return nil, Config{}, fmt.Errorf("%s document %d, %s requires apiVersion %s", r.file, r.index+1, id.Kind, want)
			}
			return nil, Config{}, fmt.Errorf("%s document %d, unknown resource kind", r.file, r.index+1)
		}
	}
	return rr, c, nil
}

func (f Files) resources() ([]location, error) {
	rr, _, err := f.collection()
	return rr, err
}

// Catalog returns the API identities visible at this revision. Call Draft
// before exposing any declarations or accepting a transaction.
func (f Files) Catalog() (*catalog.Catalog, error) {
	_, c, err := f.collection()
	if err != nil {
		return nil, err
	}
	return c.Catalog(), nil
}
