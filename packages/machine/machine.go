// Package machine defines an existing physical or virtual machine.
package machine

import (
	"embed"

	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/resources"
)

//go:embed crds/*.yaml
var definitions embed.FS

// New reconciles only the Machine CRD.
func New() base.Reconciler { return resources.Definitions(definitions) }

var Machines = schema.GroupVersionResource{Group: "chomage.dev", Version: "v1", Resource: "machines"}

type Spec struct {
	Provisioning *Provisioning `json:"provisioning,omitempty"`
}

type Provisioning struct {
	SSH SSH `json:"ssh"`
}

// SSH describes optional provisioning access as seen by the client.
type SSH struct {
	Address string `json:"address"`
	Port    uint16 `json:"port,omitempty"`
	User    string `json:"user,omitempty"`
	Key     string `json:"key"`
	HostKey string `json:"hostKey,omitempty"`
}
