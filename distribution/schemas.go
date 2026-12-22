// Package distribution selects the Applications whose APIs ship together.
package distribution

import (
	_ "embed"
	"io/fs"
	"regexp"
	"strings"

	"github.com/theking90000/chomage/applications"
)

//go:embed crds/owners.txt
var owners string

// Schemas returns the distribution's CRDs by Application-relative path.
// Missing or ambiguous build inputs must never yield a partial catalog.
func Schemas() map[string][]byte {
	selected := make(map[string][]byte)
	validOwner := regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	previous := ""
	for _, owner := range strings.Split(strings.TrimSpace(owners), "\n") {
		if owner <= previous || !validOwner.MatchString(owner) {
			panic("expected a sorted list of unique Application names in distribution/crds/owners.txt")
		}
		previous = owner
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
