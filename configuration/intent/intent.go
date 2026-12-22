// Package intent is the only input contract of an instance.
package intent

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/editor/api"
	"github.com/theking90000/chomage/applications/networking/api"
	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/applications/updater/api"
	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/distribution"
)

const MaxDocument = 1 << 20

// Config is the public state derived from resource streams. Use Files.Compile
// or Files.Draft to read them and Split to create a new set of resources.
type Config struct {
	// Bootstrap projections retain a read-only reference to the original
	// declaration map for references outside the enrolled machine set.
	declaredMachines map[string]coreapi.Machine

	// Declarations whose domain logic belongs entirely to an Application.
	// Keep them available for Split without requiring a Go projection.
	untyped []Resource[map[string]any]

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
}

type Cluster struct {
	Network    string                 `yaml:"network,omitempty"`
	Operator   coreapi.OperatorConfig `yaml:"operator,omitempty"`
	Updater    coreapi.UpdaterConfig  `yaml:"updater,omitempty"`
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

var errorLine = regexp.MustCompile(`line ([0-9]+)`)

// Never echo raw YAML or decoder errors. An invalid document may contain secrets.
func badYAML(err error) error {
	msg := "invalid YAML, unknown field, duplicate key or incorrect type"
	if m := errorLine.FindStringSubmatch(err.Error()); len(m) == 2 {
		return fmt.Errorf("line %s, %s", m[1], msg)
	}
	return errors.New(msg)
}

func checkTree(kind GroupKind, node *yaml.Node, path ...string) error {
	if node == nil || len(path) > 32 {
		return errors.New("configuration nesting exceeds the limit")
	}
	if node.Anchor != "" || node.Alias != nil || node.Style&yaml.TaggedStyle != 0 || node.Tag == "!!merge" || node.Tag == "!!null" {
		return fmt.Errorf("line %d, null values, anchors, aliases, merges and tags are forbidden", node.Line)
	}
	if node.Kind == yaml.ScalarNode && len(path) > 1 && path[0] == "spec" {
		typ, format := schemas.FieldType(catalog.GroupKind(kind), path[1:])
		if typ == "boolean" {
			if node.Tag != "!!bool" || (node.Value != "true" && node.Value != "false") {
				return fmt.Errorf("line %d, %s requires unquoted true or false", node.Line, strings.Join(path, "."))
			}
			return nil
		}
		// Typed int64 fields never pass through the float64 chart values decoder.
		if typ == "integer" && format == "int64" && node.Tag != "!!str" {
			if node.Tag != "!!int" || !json.Valid([]byte(node.Value)) {
				return fmt.Errorf("line %d, expected a decimal integer", node.Line)
			}
			return nil
		}
	}
	switch {
	case kind.Group == CoreGroup:
		if err := coreapi.ValidateYAML(kind.Kind, path, node); err != nil {
			return err
		}
	case kind == (GroupKind{UpdaterGroup, "UpdatePolicy"}):
		if err := updaterapi.ValidateYAML(path, node); err != nil {
			return err
		}
	}
	if node.Kind == yaml.ScalarNode && !validScalar(node, path) {
		return fmt.Errorf("line %d, quote ambiguous strings and use lossless decimal numbers", node.Line)
	}
	for i, c := range node.Content {
		sub := path
		switch node.Kind {
		case yaml.MappingNode:
			if i%2 == 0 {
				if c.Tag != "!!str" {
					return fmt.Errorf("line %d, expected a string key", c.Line)
				}
			} else {
				sub = append(path, node.Content[i-1].Value)
			}
		case yaml.SequenceNode:
			sub = append(path, "")
		}
		if err := checkTree(kind, c, sub...); err != nil {
			return err
		}
	}
	return nil
}

// YAML 1.1 readers can turn plain strings into booleans or sexagesimal
// numbers. Quoting preserves their meaning through Kustomize and Helm.
var ambiguousString = regexp.MustCompile(`^(?:[yYnN]|yes|Yes|YES|no|No|NO|on|On|ON|off|Off|OFF|[-+]?[1-9][0-9_]*(?::[0-5]?[0-9])+(?:[.][0-9_]*)?)$`)

// Inspect the original tags before yaml.v3 can coerce a boolean into a
// string identity. checkTree handles the explicitly boolean fields first.
func validScalar(n *yaml.Node, path []string) bool {
	if n.Tag == "!!str" {
		return n.Style != 0 || !ambiguousString.MatchString(n.Value)
	}
	if len(path) < 2 || path[0] != "spec" {
		return false
	}
	return n.Tag == "!!bool" && (n.Value == "true" || n.Value == "false") ||
		(n.Tag == "!!int" || n.Tag == "!!float") && losslessNumber(n.Value)
}

// The JSON patch step uses float64. Reject non-decimal YAML forms and
// numbers whose decimal value would silently change during the round trip.
func losslessNumber(raw string) bool {
	if len(raw) > 128 || !json.Valid([]byte(raw)) {
		return false
	}
	f, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.Abs(f) >= 1<<53 {
		return false
	}
	if f == 0 {
		// Avoid expanding an unbounded negative exponent after underflow.
		mantissa, _, _ := strings.Cut(strings.ToLower(raw), "e")
		return !strings.ContainsAny(mantissa, "123456789")
	}
	exact, ok := new(big.Rat).SetString(raw)
	rendered, _ := new(big.Rat).SetString(strconv.FormatFloat(f, 'g', -1, 64))
	return ok && exact.Cmp(rendered) == 0
}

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
	if len(c.Permissions) != 0 && !distribution.Includes("editor") {
		return errors.New("Permission requires a distribution with the editor")
	}
	if err := editorapi.ValidatePermissions(c.Permissions, c.Applications, schemas); err != nil {
		return err
	}
	if !distribution.Includes("updater") && (c.Cluster.Updater.Platform || len(c.UpdatePolicies) != 0) {
		return errors.New("Cluster.spec.updater.platform and UpdatePolicy require a distribution with the updater")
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
