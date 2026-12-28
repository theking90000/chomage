// Package etcd maintains the EtcdConfiguration definition and reads its declarations.
package etcd

import (
	"context"
	"embed"
	"fmt"

	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/resources"
)

//go:embed crds/*.yaml
var definitions embed.FS

func New() base.Reconciler { return resources.Definitions(definitions) }

var configurations = schema.GroupVersionResource{Group: "etcd.chomage.dev", Version: "v1", Resource: "etcdconfigurations"}

type Spec struct {
	CA string `json:"ca"`
}

// Current reads the CA reference without decrypting it or contacting etcd.
func Current(ctx context.Context, name string) (Spec, resources.Revision, error) {
	var spec Spec
	rev, err := resources.ReadSpec(ctx, configurations, "EtcdConfiguration", name, &spec)
	if err != nil {
		return Spec{}, resources.Revision{}, err
	}
	if len(validation.IsDNS1123Subdomain(spec.CA)) != 0 {
		return Spec{}, resources.Revision{}, fmt.Errorf("invalid CA Credential reference in EtcdConfiguration %s", name)
	}
	return spec, rev, nil
}
