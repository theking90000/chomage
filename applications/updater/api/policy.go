// Package updaterapi defines the updater resource contracts.
package updaterapi

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/Masterminds/semver/v3"
)

const Group = "updater.chomage.dev"

type UpdatePolicy struct {
	Applications []string    `yaml:"applications" json:"applications"`
	Track        UpdateTrack `yaml:"track" json:"track"`
	Interval     string      `yaml:"interval" json:"interval"`
	Mode         string      `yaml:"mode" json:"mode"`
}

type UpdateTrack struct {
	Semver string `yaml:"semver,omitempty" json:"semver,omitempty"`
	Tag    string `yaml:"tag,omitempty" json:"tag,omitempty"`
}

var ociTag = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$`)

// Constraint expresses relative tracks in Flux's SemVer grammar. Apply the
// current pin as a floor to every alternative, even if its tag disappears.
func (t UpdateTrack) Constraint(current *semver.Version) string {
	floor := ">=" + current.String()
	switch t.Semver {
	case "patch":
		return fmt.Sprintf("%s %d.%d.x", floor, current.Major(), current.Minor())
	case "minor":
		return fmt.Sprintf("%s %d.x", floor, current.Major())
	case "stable":
		return floor
	}
	parts := strings.Split(t.Semver, "||")
	for i, part := range parts {
		parts[i] = floor + ", " + strings.TrimSpace(part)
	}
	return strings.Join(parts, " || ")
}

func (t UpdateTrack) Validate() error {
	if t.Tag != "" {
		if t.Semver != "" || !ociTag.MatchString(t.Tag) {
			return errors.New("expected exactly one of track.semver or a valid track.tag")
		}
		return nil
	}
	switch t.Semver {
	case "patch", "minor", "stable":
		return nil
	}
	if len(t.Semver) <= 128 {
		if _, err := semver.NewConstraint(t.Semver); err == nil {
			return nil
		}
	}
	return errors.New("expected patch, minor, stable or a semantic version constraint")
}
