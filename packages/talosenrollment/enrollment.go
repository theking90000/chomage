// Package talosenrollment defines the machine, configuration and WireGuard
// identities selected for Talos enrollment.
package talosenrollment

import (
	"embed"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/resources"
)

//go:embed crds/*.yaml
var definitions embed.FS

// New reconciles only the TalosEnrollment CRD.
func New() base.Reconciler { return resources.Definitions(definitions) }
