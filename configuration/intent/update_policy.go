package intent

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/theking90000/chomage/applications/updater/api"
	"github.com/theking90000/chomage/distribution"
)

// ValidateUpdatePolicy checks one policy before resolving its Applications.
func ValidateUpdatePolicy(p updaterapi.UpdatePolicy) error {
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
	if !distribution.Includes("updater") && (c.Cluster.Updater.Platform || len(c.UpdatePolicies) != 0) {
		return errors.New("Cluster.spec.updater.platform and UpdatePolicy require a distribution with the updater")
	}
	owners := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(c.UpdatePolicies)) {
		p := c.UpdatePolicies[name]
		if !Name(name) {
			return errors.New("invalid UpdatePolicy name")
		}
		if err := ValidateUpdatePolicy(p); err != nil {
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
