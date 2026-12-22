// Package distribution selects the Applications whose APIs and components ship together.
package distribution

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strings"

	"github.com/theking90000/chomage/applications"
)

const DefaultRegistry = "ghcr.io/theking90000/chomage"

//go:embed applications.txt
var selection string

//go:embed components.json
var inventory []byte

type application struct {
	Name     string   `json:"application"`
	Images   []string `json:"images"`
	Required bool     `json:"required"`
	Requires []string `json:"requires"`
}

// Component identifies a release template within its owning Application.
type Component struct {
	Application string
	Image       string
}

var owners = strings.Split(strings.TrimSpace(selection), "\n")
var components = func() []Component {
	selected, err := selectComponents(owners)
	if err != nil {
		panic(err)
	}
	return selected
}()

func selectComponents(owners []string) ([]Component, error) {
	var apps []application
	if err := json.Unmarshal(inventory, &apps); err != nil {
		return nil, err
	}
	validName := regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	known := make(map[string]bool)
	for _, app := range apps {
		if !validName.MatchString(app.Name) || known[app.Name] || len(app.Images) == 0 {
			return nil, fmt.Errorf("invalid Application %q in distribution/components.json", app.Name)
		}
		known[app.Name] = true
	}
	for i, owner := range owners {
		if i > 0 && owner <= owners[i-1] {
			return nil, fmt.Errorf("expected a sorted list of unique Application names in distribution/applications.txt")
		}
		if !known[owner] {
			return nil, fmt.Errorf("unknown Application %q in distribution/applications.txt", owner)
		}
	}
	var selected []Component
	seen := make(map[string]bool)
	for _, app := range apps {
		if !slices.Contains(owners, app.Name) {
			if app.Required {
				return nil, fmt.Errorf("distribution requires %s", app.Name)
			}
			continue
		}
		for _, dependency := range app.Requires {
			if !slices.Contains(owners, dependency) {
				return nil, fmt.Errorf("%s requires %s", app.Name, dependency)
			}
		}
		for _, image := range app.Images {
			if !validName.MatchString(image) || seen[image] {
				return nil, fmt.Errorf("invalid or duplicate component %q", image)
			}
			seen[image] = true
			selected = append(selected, Component{app.Name, image})
		}
	}
	return selected, nil
}

// Includes reports whether this build ships the named Application.
func Includes(name string) bool { return slices.Contains(owners, name) }

// Components lists the selected components in release order.
func Components() []Component { return slices.Clone(components) }

// Schemas returns the distribution's CRDs by Application-relative path.
// Missing or ambiguous build inputs must never yield a partial catalog.
func Schemas() map[string][]byte {
	selected := make(map[string][]byte)
	for _, owner := range owners {
		paths, err := fs.Glob(applications.Schemas, owner+"/crds/*.yaml")
		if err != nil || len(paths) == 0 {
			panic("missing API definitions for " + owner)
		}
		for _, path := range paths {
			data, err := applications.Schemas.ReadFile(path)
			if err != nil {
				panic(err)
			}
			selected[path] = data
		}
	}
	return selected
}
