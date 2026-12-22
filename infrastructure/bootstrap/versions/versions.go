// Package versions owns the combination this CLI can install. Loading an
// instance and inspecting it with existing credentials do not require a match.
package versions

import (
	"fmt"
	"strings"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
)

const (
	Talos      = "v1.14.8"
	Kubernetes = "v1.37.1"
	Flux       = "v2.10.2"
)

func Check(c instance.Cluster) error {
	var unsupported []string
	for _, pin := range []struct{ component, requested, supported string }{
		{"Talos", c.Talos, Talos},
		{"Kubernetes", c.Kubernetes, Kubernetes},
		{"Flux", c.Flux, Flux},
	} {
		if pin.requested == pin.supported {
			continue
		}
		if !coreapi.Version(pin.requested) {
			return fmt.Errorf("invalid %s version", pin.component)
		}
		unsupported = append(unsupported, pin.component+" "+pin.requested)
	}
	if len(unsupported) > 0 {
		return fmt.Errorf("this Chomage binary cannot install %s. It supports Talos %s, Kubernetes %s and Flux %s",
			strings.Join(unsupported, ", "), Talos, Kubernetes, Flux)
	}
	return nil
}
