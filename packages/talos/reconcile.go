package talos

import (
	"embed"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/resources"
)

//go:embed crds/*.yaml
var definitions embed.FS

// New reconciles only the Cluster and TalosConfiguration CRDs.
func New() base.Reconciler { return resources.Definitions(definitions) }
