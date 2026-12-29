// Package names resolves fully qualified DNS names against declared zones.
package names

import (
	"regexp"
	"strings"
)

var hostname = regexp.MustCompile(`^(\*\.)?([a-z0-9_-]{1,63}\.)*[a-z0-9_-]{1,63}$`)

func Canonical(name string) string { return strings.ToLower(strings.TrimSuffix(name, ".")) }

// Domain selects the longest declared suffix on DNS label boundaries.
func Domain[T any](name string, all map[string]T) string {
	name = Canonical(name)
	if len(name) > 253 || !hostname.MatchString(name) {
		return ""
	}
	for name != "" {
		if _, ok := all[name]; ok {
			return name
		}
		_, name, _ = strings.Cut(name, ".")
	}
	return ""
}
