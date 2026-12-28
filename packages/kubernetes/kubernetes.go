// Package kubernetes maintains KubernetesConfiguration and connects to the managed cluster.
package kubernetes

import (
	"context"
	"embed"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/kubernetes/config"
	"github.com/theking90000/chomage/packages/resources"
)

//go:embed crds/*.yaml
var definitions embed.FS

func New() base.Reconciler { return resources.Definitions(definitions) }

type Spec = config.Spec

// Current reads the declaration without decrypting credentials or dialing the target cluster.
func Current(ctx context.Context, name string) (Spec, resources.Revision, error) {
	return config.Current(ctx, name)
}
