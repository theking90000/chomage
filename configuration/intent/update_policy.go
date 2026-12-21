package intent

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/blang/semver/v4"
)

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

func (p UpdatePolicy) Validate() error {
	if len(p.Applications) == 0 {
		return errors.New("expected at least one Application")
	}
	seen := map[string]bool{}
	for _, name := range p.Applications {
		if !Name(name) || len(name) > 48 || seen[name] {
			return errors.New("expected distinct Application names")
		}
		seen[name] = true
	}
	if p.Mode != "Notify" && p.Mode != "Automatic" {
		return errors.New("mode must be Notify or Automatic")
	}
	if d, err := time.ParseDuration(p.Interval); err != nil || d <= 0 {
		return errors.New("interval must be a positive duration")
	}
	return p.Track.Validate()
}

func (c Config) validateUpdatePolicies() error {
	owners := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(c.UpdatePolicies)) {
		p := c.UpdatePolicies[name]
		if !Name(name) {
			return errors.New("invalid UpdatePolicy name")
		}
		if err := p.Validate(); err != nil {
			return fmt.Errorf("UpdatePolicy %s, %w", name, err)
		}
		for _, app := range p.Applications {
			if _, ok := c.Applications[app]; !ok {
				return fmt.Errorf("UpdatePolicy %s references missing Application %s", name, app)
			}
			if p.Mode == "Automatic" && c.Applications[app].Namespace == IsolatedNamespace {
				return fmt.Errorf("UpdatePolicy %s must use Notify for isolated Application %s", name, app)
			}
			if owner := owners[app]; owner != "" {
				return fmt.Errorf("Application %s belongs to both UpdatePolicy %s and %s", app, owner, name)
			}
			owners[app] = name
		}
	}
	return nil
}
