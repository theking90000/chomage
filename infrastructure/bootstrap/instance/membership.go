package instance

import (
	"errors"
	"maps"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/configuration/resources"
)

func decodeNamed[T any](r resources.Location, dst *map[string]T) error {
	var spec T
	if err := r.Decode(&spec); err != nil {
		return err
	}
	if *dst == nil {
		*dst = map[string]T{}
	}
	(*dst)[r.Doc.Metadata.Name] = spec
	return nil
}

// Resolve references only after reading every document. A Machine alone
// never authorizes provisioning or grants membership in a network.
func (c Config) bind(keys coreapi.KeySet) error {
	if err := coreapi.BindClusterMembers(c.Machines, c.ClusterMembers); err != nil {
		return err
	}
	return c.NetworkInputs().Validate(keys)
}

func (c Config) NetworkInputs() networkplan.Inputs {
	return networkplan.Inputs{
		Management: c.Cluster.Network,
		Networks:   c.Networks,
		Members:    c.NetworkMembers,
		Machines:   c.Machines,
	}
}

// NodeAddress is the Kubernetes node and etcd address. Missing tunnel
// assignments fail closed. They must never fall back to a public locator.
func (c Config) NodeAddress(name string) string {
	if c.Tunnel != nil {
		return c.Tunnel.Peers[name].Address
	}
	return c.Machines[name].Address
}

// Only the selected network supplies Kubernetes addresses and recovery access.
func (c Config) Bootstrap(public map[string]string, keys coreapi.KeySet) (Config, error) {
	all := c
	c = Installation{Machines: all.Machines}.View(all)
	maps.DeleteFunc(c.Machines, func(_ string, m coreapi.Machine) bool { return m.Role == "" })
	c.declaredMachines = all.Machines
	if len(c.ControlPlanes()) == 0 {
		return Config{}, errors.New("bootstrap requires at least one control plane")
	}
	var err error
	c.Tunnel, c.Additional, err = all.NetworkInputs().Resolve(c.Machines, public, keys)
	if err != nil {
		return Config{}, err
	}
	if err := c.Tunnel.Validate(c.Machines, c.GitOps != nil, true); err != nil {
		return Config{}, err
	}
	return c, nil
}
