// Package config validates the public inputs shared by the wizard and controller.
package config

import (
	"path"
	"regexp"
	"strings"
	"unicode/utf8"
)

var section = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$`)

func ValidRemote(name string) bool { return section.MatchString(name) }

func ValidClass(parent, policy, cache string) bool {
	switch cache {
	case "", "off", "minimal", "writes", "full":
	default:
		return false
	}
	return (policy == "Shared" || policy == "PerClaim") && parent != "" && utf8.RuneCountInString(parent) <= 1024 &&
		strings.TrimSpace(parent) == parent && !strings.ContainsAny(parent, "$\x00") &&
		!path.IsAbs(parent) && path.Clean(parent) == parent && parent != "." && parent != ".." && !strings.HasPrefix(parent, "../")
}
