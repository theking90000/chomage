// Package applications composes application modules into an inspectable catalog.
package applications

import (
	"errors"
	"strings"

	"github.com/theking90000/chomage/applications/http"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const Inventory = "chomage-inventory"

func Applications(c intent.Config) ([]kubernetes.Object, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	if c.GitOps == nil {
		return nil, errors.New("no GitOps destination configured")
	}
	inventory := kubernetes.Resource("v1", "ConfigMap", c.GitOps.WorkloadNamespace, Inventory, kubernetes.Fields{"data": kubernetes.Fields{"services": strings.Join(c.ServiceNames(), ",")}})
	out := []kubernetes.Object{inventory}
	for _, name := range c.ServiceNames() {
		s := c.Services[name]
		switch s.Kind {
		case "http":
			out = append(out, httpapp.Objects(c, name, s)...)
		default:
			return nil, errors.New("unknown service kind")
		}
	}
	return out, nil
}
func Render(c intent.Config) ([]byte, error) {
	objects, err := Applications(c)
	if err != nil {
		return nil, err
	}
	return kubernetes.YAML(objects)
}
