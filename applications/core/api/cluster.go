// Package coreapi defines the core resource contracts.
package coreapi

import (
	"errors"
	"fmt"
	"maps"
	"slices"
)

type ClusterSpec struct {
	Network    string         `yaml:"network,omitempty"`
	Operator   OperatorConfig `yaml:"operator,omitempty"`
	Updater    UpdaterConfig  `yaml:"updater,omitempty"`
	Repository string         `yaml:"repository,omitempty"`
	Talos      string         `yaml:"talos"`
	Kubernetes string         `yaml:"kubernetes"`
	Flux       string         `yaml:"flux"`
}

type UpdaterConfig struct {
	Platform bool `yaml:"platform"`
}

type OperatorConfig struct {
	SelfUpdate bool `yaml:"selfUpdate"`
}

type ClusterMember struct {
	Machine string `yaml:"machine"`
	Role    string `yaml:"role"`
}

type RetiredMachine struct {
	UUID string `yaml:"uuid"`
}

// BindClusterMembers assigns the declared roles to a fresh Machine inventory.
// Network observers can limit both collections to the referenced machines.
func BindClusterMembers(machines map[string]Machine, members map[string]ClusterMember) error {
	if len(members) == 0 {
		return nil
	}
	// Validation errors become Network condition messages. Pick the same
	// conflicting declaration on every reconciliation.
	for _, name := range slices.Sorted(maps.Keys(machines)) {
		if machines[name].Role != "" {
			return fmt.Errorf("Machine %s specifies a role, move it to ClusterMember", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(members)) {
		member := members[name]
		m, ok := machines[member.Machine]
		if !ok {
			return fmt.Errorf("ClusterMember %s references unknown Machine %s", name, member.Machine)
		}
		if m.Role != "" {
			return fmt.Errorf("ClusterMember %s duplicates the assignment for Machine %s", name, member.Machine)
		}
		if member.Role != "controlplane" && member.Role != "worker" {
			return fmt.Errorf("ClusterMember %s requires role controlplane or worker", name)
		}
		m.Role = member.Role
		machines[member.Machine] = m
	}
	return nil
}

func (cl ClusterSpec) Validate(name string) error {
	if !Name(name) {
		return errors.New("cluster.name must be a short DNS label")
	}
	for _, v := range []string{cl.Talos, cl.Kubernetes, cl.Flux} {
		if !Version(v) {
			return errors.New("pin cluster.talos, kubernetes and flux using vX.Y.Z")
		}
	}
	return nil
}
