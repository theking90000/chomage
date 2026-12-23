// Package instance projects authored resources into the typed inventory used
// by bootstrap. Trust and installation observations remain local to the run.
package instance

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/editor/api"
	"github.com/theking90000/chomage/applications/networking/api"
	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/applications/updater/api"
	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/distribution"
)

// Config is the public state derived from resource streams. Use Compile
// or Draft to read them and Split to create a new set of resources.
type Config struct {
	// Bootstrap projections retain a read-only reference to the original
	// declaration map for references outside the enrolled machine set.
	declaredMachines map[string]coreapi.Machine

	// Declarations whose domain logic belongs entirely to an Application.
	// Keep them available for Split without requiring a Go projection.
	untyped []resources.Resource[map[string]any]

	Cluster          Cluster
	Tunnel           *networkplan.ResolvedNetwork            `yaml:"-"`          // Management network resolved at bootstrap.
	Additional       map[string]*networkplan.ResolvedNetwork `json:"-" yaml:"-"` // Other resolved networks on managed machines.
	Machines         map[string]coreapi.Machine
	Networks         map[string]networkingapi.Network
	NetworkMembers   map[string]networkingapi.NetworkMember
	ClusterMembers   map[string]coreapi.ClusterMember
	ClusterAccess    map[string]networkingapi.ClusterAccess
	KubernetesAccess map[string]coreapi.KubernetesAccess
	Retired          map[string]string // name -> previous system UUID
	GitOps           *coreapi.GitOps
	Applications     map[string]coreapi.Application
	Permissions      map[string]editorapi.Permission
	UpdatePolicies   map[string]updaterapi.UpdatePolicy
	Registries       map[string]coreapi.Registry
	KeyDeliveries    map[string]coreapi.KeyDelivery `json:"-" yaml:"-"`
}

type Cluster struct {
	Network    string                 `yaml:"network,omitempty"`
	Operator   coreapi.OperatorConfig `yaml:"operator,omitempty"`
	Name       string                 `yaml:"name"`
	Talos      string                 `yaml:"talos"`
	Kubernetes string                 `yaml:"kubernetes"`
	Flux       string                 `yaml:"flux"`
	Trust      Trust                  `yaml:"-"`
}

type Trust struct {
	TalosCA      string `yaml:"talosCA"`
	KubernetesCA string `yaml:"kubernetesCA"`
	SystemUID    string `yaml:"systemUID,omitempty"`
	Pending      string `yaml:"pending,omitempty" json:",omitempty"`
	Joining      string `yaml:"joining,omitempty" json:",omitempty"`
	// ServiceAccountIssuer is observed from the authenticated Kubernetes API.
	ServiceAccountIssuer string `yaml:"-" json:"-"`
}

// A worker join retains the system UID and names the only guest eligible
// for a machine operation. Only the initial hub can enter StartingEtcd.
// These constraints exist only in the live installer.
const (
	Prepared     = "prepared"
	Installing   = "installing"
	StartingEtcd = "starting-etcd"
)

func (c Config) Names() []string { return slices.Sorted(maps.Keys(c.Machines)) }

func (c Config) Validate() error {
	return c.validate(false)
}

// ValidateAccess checks what a client needs before reading a live system.
// The certificate authorities come from the unlocked signers. A Kubernetes
// UID and hardware observations can only be obtained after authenticating.
// This check alone never permits a write to either API.
func (c Config) ValidateAccess() error {
	t := c.Cluster.Trust
	if t.Pending != "" || t.Joining != "" {
		return c.ValidateCredentials()
	}
	if !coreapi.Digest(t.TalosCA) || !coreapi.Digest(t.KubernetesCA) || t.TalosCA == t.KubernetesCA ||
		(t.SystemUID != "" && !coreapi.UUID(t.SystemUID)) || len(c.ControlPlanes()) == 0 {
		return errors.New("expected distinct authenticated Talos and Kubernetes signers and a control plane")
	}
	if c.Tunnel != nil && c.Tunnel.Peers[c.Tunnel.Hub].Address == "" {
		return errors.New("missing declared hub endpoint")
	}
	c.Cluster.Trust = Trust{}
	return c.validate(true)
}

// ValidateCredentials also accepts a cryptographically pinned installation
// or a bound cluster with waiting workers. Only offline client checks and
// the installer call it. General use still requires Validate.
func (c Config) ValidateCredentials() error {
	return c.validate(c.Cluster.Trust != (Trust{}) && c.NeedsInstallation())
}

func (c Config) validate(draft bool) error {
	for name, access := range c.KubernetesAccess {
		if err := access.Validate(name); err != nil {
			return fmt.Errorf("KubernetesAccess %s, %w", name, err)
		}
	}
	if err := c.NetworkInputs().ValidateClusterAccess(c.Cluster.Name, c.Tunnel, c.ClusterAccess); err != nil {
		return err
	}
	cl := c.Cluster
	if err := c.ClusterResource().Validate(cl.Name); err != nil {
		return err
	}
	t := cl.Trust
	if draft && t == (Trust{}) {
		// Editing an unbound template is safe. Live observation always calls Validate.
	} else if !coreapi.Digest(t.TalosCA) || !coreapi.Digest(t.KubernetesCA) || t.TalosCA == t.KubernetesCA {
		return errors.New("cluster.trust requires two different SHA-256 fingerprints")
	} else if t.Pending != "" {
		if !draft || c.GitOps == nil || !c.GitOps.SingleBranch() || (len(c.Retired) > 0 && t.SystemUID == "") ||
			!slices.Contains([]string{Prepared, Installing, StartingEtcd}, t.Pending) {
			return errors.New("installation targets cannot authorize ordinary cluster access")
		}
		if err := c.validateTarget(); err != nil {
			return err
		}
	} else if t.Joining != "" || !coreapi.UUID(t.SystemUID) {
		return errors.New("cluster.trust requires the kube-system UID")
	}
	unbound := draft && t == (Trust{})
	discover := func(name string) bool { return draft && c.GitOps != nil && (unbound || c.waiting(name)) }
	if err := coreapi.ValidateMachines(c.Machines, c.Retired, unbound, discover); err != nil {
		return err
	}
	if c.Tunnel != nil {
		if err := c.Tunnel.Validate(c.Machines, c.GitOps != nil, draft); err != nil {
			return err
		}
	}
	declarations := c.declaredMachines
	if declarations == nil {
		declarations = c.Machines
	}
	if err := coreapi.ValidateApplications(c.GitOps, c.Applications, c.Registries, declarations); err != nil {
		return err
	}
	for name, registry := range c.Registries {
		for _, rule := range registry.RuntimeRules {
			group := rule.APIGroups[0]
			if catalog.ExternalGroup(group) {
				continue
			}
			for _, resource := range rule.Resources {
				if !slices.Contains(distribution.Catalog().GroupResources(group), resource) {
					return fmt.Errorf("Registry/%s runtimeRules requires a declaration resource, got %s/%s", name, group, resource)
				}
			}
		}
	}
	if len(c.Permissions) != 0 && !distribution.Includes("editor") {
		return errors.New("Permission requires a distribution with the editor")
	}
	if err := editorapi.ValidatePermissions(c.Permissions, c.Applications, distribution.Catalog()); err != nil {
		return err
	}
	if !distribution.Includes("updater") && len(c.UpdatePolicies) != 0 {
		return errors.New("UpdatePolicy requires a distribution with the updater")
	}
	return updaterapi.ValidateUpdatePolicies(c.UpdatePolicies, c.Applications)
}

func (c Config) ControlPlanes() []string {
	var names []string
	for _, n := range c.Names() {
		if c.Machines[n].Role == "controlplane" {
			names = append(names, n)
		}
	}
	return names
}

func (c Config) UsesAddress(address string) bool {
	return slices.ContainsFunc(c.ControlPlanes(), func(n string) bool { return strings.EqualFold(c.Machines[n].Address, address) })
}
