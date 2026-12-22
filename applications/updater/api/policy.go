// Package updaterapi defines the updater resource contracts.
package updaterapi

import (
	"errors"
	"regexp"
	"strings"

	"github.com/blang/semver/v4"
)

const Group = "updater.chomage.dev"

type UpdatePolicy struct {
	Applications        []string    `yaml:"applications" json:"applications"`
	Track               UpdateTrack `yaml:"track" json:"track"`
	Interval            string      `yaml:"interval" json:"interval"`
	Mode                string      `yaml:"mode" json:"mode"`
	AllowPlatformUpdate bool        `yaml:"allowPlatformUpdate,omitempty" json:"allowPlatformUpdate,omitempty"`
}

type UpdateTrack struct {
	Semver string `yaml:"semver,omitempty" json:"semver,omitempty"`
	Tag    string `yaml:"tag,omitempty" json:"tag,omitempty"`
}

var ociTag = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$`)

// Range resolves relative tracks independently for each application.
// Only stable candidates are offered to the returned predicate.
func (t UpdateTrack) Range(current semver.Version) (semver.Range, error) {
	switch t.Semver {
	case "patch":
		return func(v semver.Version) bool { return v.Major == current.Major && v.Minor == current.Minor }, nil
	case "minor":
		return func(v semver.Version) bool { return v.Major == current.Major }, nil
	case "stable":
		return func(semver.Version) bool { return true }, nil
	}
	// Parse alternatives independently. ParseRange can otherwise accept
	// an empty alternative and build an OR with a nil predicate.
	invalid := errors.New("expected patch, minor, stable or a semantic version constraint")
	if len(t.Semver) > 128 {
		return nil, invalid
	}
	var match semver.Range
	for part := range strings.SplitSeq(t.Semver, "||") {
		r, err := semver.ParseRange(strings.TrimSpace(part))
		if err != nil || r == nil {
			return nil, invalid
		}
		if match == nil {
			match = r
		} else {
			match = match.OR(r)
		}
	}
	return match, nil
}

func (t UpdateTrack) Validate() error {
	if t.Tag != "" {
		if t.Semver != "" || !ociTag.MatchString(t.Tag) {
			return errors.New("expected exactly one of track.semver or a valid track.tag")
		}
		return nil
	}
	_, err := t.Range(semver.Version{})
	return err
}
