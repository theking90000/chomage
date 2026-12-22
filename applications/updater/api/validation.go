package updaterapi

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/theking90000/chomage/applications/core/api"
	"go.yaml.in/yaml/v3"
)

// ValidateYAML checks the original keys before an omitted field and an
// explicitly empty string both decode to the same UpdateTrack.
func ValidateYAML(path []string, node *yaml.Node) error {
	if slices.Equal(path, []string{"spec", "track"}) && node.Kind == yaml.MappingNode && len(node.Content) != 2 {
		return fmt.Errorf("line %d, expected exactly one of spec.track.semver or spec.track.tag", node.Line)
	}
	return nil
}

// Validate checks one policy before resolving its Applications.
func (p UpdatePolicy) Validate() error {
	if len(p.Applications) == 0 {
		return errors.New("expected at least one Application")
	}
	seen := map[string]bool{}
	for _, name := range p.Applications {
		if !coreapi.ApplicationName(name) || seen[name] {
			return errors.New("expected distinct Application names")
		}
		seen[name] = true
	}
	if p.Mode != "Notify" && p.Mode != "Automatic" {
		return errors.New("mode must be Notify or Automatic")
	}
	if p.AllowPlatformUpdate && !p.AutomaticPlatform() {
		return errors.New("allowPlatformUpdate requires Automatic mode and Application/chomage as a target")
	}
	if d, err := time.ParseDuration(p.Interval); err != nil || d <= 0 {
		return errors.New("interval must be a positive duration")
	}
	return p.Track.Validate()
}

func (p UpdatePolicy) AutomaticPlatform() bool {
	return p.Mode == "Automatic" && slices.Contains(p.Applications, coreapi.PlatformName)
}

// DelegatesPlatform authorizes requesting a new Git pin. Deploying the
// selected digest remains a separate decision.
func (p UpdatePolicy) DelegatesPlatform() bool {
	return p.AllowPlatformUpdate && p.AutomaticPlatform()
}

// PlatformDelegated derives the bootstrap grant from the validated policies.
func PlatformDelegated(policies map[string]UpdatePolicy) bool {
	for _, p := range policies {
		if p.DelegatesPlatform() {
			return true
		}
	}
	return false
}

func (p UpdatePolicy) AllowsNamespace(namespace string) bool {
	return namespace != coreapi.IsolatedNamespace || p.Mode == "Notify"
}

func ValidateUpdatePolicies(policies map[string]UpdatePolicy, applications map[string]coreapi.Application) error {
	owners := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(policies)) {
		p := policies[name]
		if !coreapi.Name(name) {
			return errors.New("invalid UpdatePolicy name")
		}
		if err := p.Validate(); err != nil {
			return fmt.Errorf("UpdatePolicy %s, %w", name, err)
		}
		for _, app := range p.Applications {
			target, ok := applications[app]
			if !ok {
				return fmt.Errorf("UpdatePolicy %s references missing Application %s", name, app)
			}
			if !p.AllowsNamespace(target.Namespace) {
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
