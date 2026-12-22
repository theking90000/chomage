// Package intent is the only input contract of an instance.
package intent

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/big"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/crypto/ssh"

	"go.yaml.in/yaml/v3"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/editor/api"
	"github.com/theking90000/chomage/applications/networking/api"
	"github.com/theking90000/chomage/applications/updater/api"
	"github.com/theking90000/chomage/configuration/catalog"
)

const MaxDocument = 1 << 20

// Config is the public state derived from resource streams. Use Files.Compile
// or Files.Draft to read them and Split to create a new set of resources.
type Config struct {
	// Bootstrap projections retain a read-only reference to the original
	// declaration map for references outside the enrolled machine set.
	declaredMachines map[string]Machine

	catalog     *catalog.Catalog
	definitions map[string][]string

	// Declarations whose domain logic belongs entirely to an Application.
	// Keep them available for Split without requiring a Go projection.
	untyped []Resource[map[string]any]

	Cluster          Cluster
	Tunnel           *ResolvedNetwork            `yaml:"-"`          // Management network resolved at bootstrap.
	Additional       map[string]*ResolvedNetwork `json:"-" yaml:"-"` // Other resolved networks on managed machines.
	Machines         map[string]Machine
	Networks         map[string]networkingapi.Network
	NetworkMembers   map[string]networkingapi.NetworkMember
	ClusterMembers   map[string]coreapi.ClusterMember
	ClusterAccess    map[string]networkingapi.ClusterAccess
	KubernetesAccess map[string]KubernetesAccess
	Retired          map[string]string // name -> previous system UUID
	GitOps           *GitOps
	Applications     map[string]Application
	ApplicationAPIs  map[string]ApplicationAPI
	Permissions      map[string]editorapi.Permission
	UpdatePolicies   map[string]updaterapi.UpdatePolicy
	Registries       map[string]Registry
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

// Provisioning describes the Debian SSH target as seen from the bootstrap host.
type Provisioning struct {
	Address   string `yaml:"address"`
	User      string `yaml:"user,omitempty"`
	Port      uint16 `yaml:"port,omitempty"`
	HostKey   string `yaml:"hostKey,omitempty"`
	Link      string `yaml:"link,omitempty"`
	AdminIPv4 string `yaml:"adminIPv4,omitempty"`
}

var uplink = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,14}$`)

func validHostKey(pin string) bool {
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(pin))
	return err == nil && k.Type() == ssh.KeyAlgoED25519 && string(ssh.MarshalAuthorizedKey(k)) == pin+"\n"
}

func (p Provisioning) validate() error {
	if !Address(p.Address) || !netip.MustParseAddr(p.Address).Is4() {
		return errors.New("provisioning.address must be a direct IPv4 address")
	}
	if p.User != "" && p.User != "root" && p.User != "debian" {
		return errors.New("provisioning.user must be root or debian")
	}
	if p.HostKey != "" && !validHostKey(p.HostKey) {
		return errors.New("provisioning.hostKey must be a canonical Ed25519 host public key")
	}
	if p.Link != "" && (!uplink.MatchString(p.Link) || p.Link == "lo") {
		return errors.New("invalid provisioning uplink")
	}
	if p.AdminIPv4 == "" {
		return nil
	}
	admin, err := netip.ParsePrefix(p.AdminIPv4)
	if err != nil || !admin.Addr().Is4() || admin.Bits() != 32 || !Address(admin.Addr().String()) || admin.String() != p.AdminIPv4 {
		return errors.New("provisioning.adminIPv4 requires one canonical management source /32")
	}
	return nil
}

type Machine struct {
	Hostname     string        `yaml:"hostname,omitempty"`
	Role         string        `yaml:"role,omitempty"`
	Arch         string        `yaml:"arch,omitempty"`
	Firmware     string        `yaml:"firmware,omitempty"`
	Identity     Identity      `yaml:"identity,omitempty"`
	Provisioning *Provisioning `yaml:"provisioning,omitempty"`
	// Address is the physical IP verified on the uplink during this run.
	Address string `yaml:"-"`
	// A Talos read can identify the uplink without any earlier SSH session.
	// This value is never an instance field.
	ObservedLink string `yaml:"-" json:",omitempty"`
	// Only the installer and authenticated Talos reads supply this observation.
	ObservedIPv4 *StaticIPv4 `yaml:"-" json:"-"`
}

// StaticIPv4 describes the physical uplink on one verified machine.
type StaticIPv4 struct {
	Prefix    netip.Prefix
	Gateway   netip.Addr
	Resolvers []netip.Addr
}

// NodeHostname is the Linux hostname and Kubernetes Node name.
func (m Machine) NodeHostname(name string) string {
	if m.Hostname != "" {
		return m.Hostname
	}
	return name
}

func (m Machine) Uplink() string {
	if m.Provisioning != nil && m.Provisioning.Link != "" {
		return m.Provisioning.Link
	}
	return m.ObservedLink
}

// MAC reports whether raw is a canonical, nonzero unicast Ethernet address.
func MAC(raw string) bool {
	m, err := net.ParseMAC(raw)
	return err == nil && len(m) == 6 && m.String() == raw && m[0]&1 == 0 && raw != "00:00:00:00:00:00"
}

type Identity struct {
	UUID  string `yaml:"uuid" json:"uuid"`
	MAC   string `yaml:"mac" json:"mac"`
	Disk  string `yaml:"disk" json:"disk"`
	Bytes int64  `yaml:"bytes" json:"bytes"`
}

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
	if kind == (GroupKind{UpdaterGroup, "UpdatePolicy"}) && slices.Equal(path, []string{"spec", "track"}) && node.Kind == yaml.MappingNode && len(node.Content) != 2 {
		return fmt.Errorf("line %d, expected exactly one of spec.track.semver or spec.track.tag", node.Line)
	}
	if node.Kind == yaml.ScalarNode {
		if kind == (GroupKind{NetworkingGroup, "NetworkMember"}) && slices.Equal(path, []string{"spec", "relay"}) ||
			kind == (GroupKind{CoreGroup, "Cluster"}) && (slices.Equal(path, []string{"spec", "operator", "selfUpdate"}) || slices.Equal(path, []string{"spec", "updater", "platform"})) {
			if node.Tag != "!!bool" || (node.Value != "true" && node.Value != "false") {
				return fmt.Errorf("line %d, %s requires unquoted true or false", node.Line, strings.Join(path, "."))
			}
		} else if !validScalar(kind, node, path) {
			return fmt.Errorf("line %d, quote ambiguous strings and use lossless decimal numbers", node.Line)
		}
	}
	for i, c := range node.Content {
		sub := path
		switch node.Kind {
		case yaml.MappingNode:
			if i%2 == 0 {
				if c.Tag != "!!str" {
					return fmt.Errorf("line %d, expected a string key", c.Line)
				}
				// Check the key before a boolean value can trigger the ambiguous-string diagnostic.
				if kind == (GroupKind{CoreGroup, "Cluster"}) && slices.Equal(path, []string{"spec", "operator"}) && c.Value != "selfUpdate" {
					return fmt.Errorf("line %d, unknown field in spec.operator, expected spec.operator.selfUpdate", c.Line)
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
func validScalar(kind GroupKind, n *yaml.Node, path []string) bool {
	if n.Tag == "!!str" {
		return n.Style != 0 || !ambiguousString.MatchString(n.Value)
	}
	if len(path) < 2 || path[0] != "spec" {
		return false
	}
	if kind == (GroupKind{CoreGroup, "Cluster"}) {
		return false
	}
	if kind == (GroupKind{CoreGroup, "Machine"}) && slices.Equal(path, []string{"spec", "identity", "bytes"}) {
		return n.Tag == "!!int" && json.Valid([]byte(n.Value))
	}
	if kind == (GroupKind{CoreGroup, "Application"}) && slices.Equal(path, []string{"spec", "values", "machine"}) {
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

var (
	nameRE    = regexp.MustCompile(`^[a-z]([a-z0-9-]{0,61}[a-z0-9])?$`)
	versionRE = regexp.MustCompile(`^v[1-9][0-9]{0,3}\.(0|[1-9][0-9]{0,3})\.(0|[1-9][0-9]{0,3})$`)
	digestRE  = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
	uuidRE    = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
	diskRE    = regexp.MustCompile(`^/dev/((sd|vd|xvd)[a-z]{1,3}|nvme[0-9]+n[1-9][0-9]*|mmcblk[0-9]+)$`)
)

func Version(s string) bool { return versionRE.MatchString(s) }
func Name(s string) bool    { return nameRE.MatchString(s) }
func UUID(s string) bool {
	return uuidRE.MatchString(s) && s != "00000000-0000-0000-0000-000000000000" && s != "ffffffff-ffff-ffff-ffff-ffffffffffff"
}
func Digest(s string) bool { return digestRE.MatchString(s) }
func Address(s string) bool {
	a, err := netip.ParseAddr(s)
	return err == nil && a.IsGlobalUnicast() && !a.Is4In6() && a.Zone() == "" && a.String() == s
}

// SupportedFirmware checks a fully specified machine, including observed guests.
func SupportedFirmware(arch, firmware string) bool {
	return arch == "amd64" && (firmware == "bios" || firmware == "uefi") ||
		arch == "arm64" && firmware == "uefi"
}

// NeedsDiscovery distinguishes a new request from enrolled hardware.
// A partially populated identity is invalid and can never fall back to discovery.
func (m Machine) NeedsDiscovery() bool { return m.Identity == (Identity{}) }

func (m Machine) validate(discover bool) error {
	if m.Role != "controlplane" && m.Role != "worker" && !(discover && m.Role == "") {
		return errors.New("role must be controlplane or worker")
	}
	if m.Address != "" && !Address(m.Address) {
		return errors.New("invalid observed uplink address")
	}
	if p := m.Provisioning; p != nil {
		if err := p.validate(); err != nil {
			return err
		}
		if m.NeedsDiscovery() && (p.Link != "" || p.AdminIPv4 != "") {
			return errors.New("set uplink and administrator constraints only with a full hardware identity")
		}
	}
	if discover && m.NeedsDiscovery() {
		if m.Arch != "" && m.Arch != "amd64" && m.Arch != "arm64" {
			return errors.New("arch must be amd64 or arm64")
		}
		if m.Firmware != "" && (m.Firmware != "bios" && m.Firmware != "uefi" || m.Firmware == "bios" && m.Arch == "arm64") {
			return errors.New("firmware incompatible with arch")
		}
		return nil
	}
	if m.Arch != "amd64" && m.Arch != "arm64" {
		return errors.New("arch must be amd64 or arm64")
	}
	if !SupportedFirmware(m.Arch, m.Firmware) {
		return errors.New("firmware incompatible with arch")
	}
	if m.ObservedLink != "" && (!uplink.MatchString(m.ObservedLink) || m.ObservedLink == "lo" || m.Uplink() != m.ObservedLink) {
		return errors.New("invalid or conflicting observed uplink")
	}
	id := m.Identity
	if !UUID(id.UUID) {
		return errors.New("identity.uuid is invalid")
	}
	if !MAC(id.MAC) {
		return errors.New("identity.mac must be a canonical unicast MAC")
	}
	if !diskRE.MatchString(id.Disk) || id.Bytes < 2<<30 || id.Bytes%512 != 0 {
		return errors.New("identity.disk must be a whole disk and identity.bytes its exact capacity in bytes")
	}
	return nil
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
	if !Digest(t.TalosCA) || !Digest(t.KubernetesCA) || t.TalosCA == t.KubernetesCA ||
		(t.SystemUID != "" && !UUID(t.SystemUID)) || len(c.ControlPlanes()) == 0 {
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
	if err := c.validateClusterAccess(); err != nil {
		return err
	}
	cl := c.Cluster
	if !Name(cl.Name) {
		return errors.New("cluster.name must be a short DNS label")
	}
	for _, v := range []string{cl.Talos, cl.Kubernetes, cl.Flux} {
		if !versionRE.MatchString(v) {
			return errors.New("pin cluster.talos, kubernetes and flux using vX.Y.Z")
		}
	}
	t := cl.Trust
	if draft && t == (Trust{}) {
		// Editing an unbound template is safe. Live observation always calls Validate.
	} else if !Digest(t.TalosCA) || !Digest(t.KubernetesCA) || t.TalosCA == t.KubernetesCA {
		return errors.New("cluster.trust requires two different SHA-256 fingerprints")
	} else if t.Pending != "" {
		if !draft || c.GitOps == nil || !c.GitOps.SingleBranch() || (len(c.Retired) > 0 && t.SystemUID == "") ||
			!slices.Contains([]string{Prepared, Installing, StartingEtcd}, t.Pending) {
			return errors.New("installation targets cannot authorize ordinary cluster access")
		}
		if err := c.validateTarget(); err != nil {
			return err
		}
	} else if t.Joining != "" || !UUID(t.SystemUID) {
		return errors.New("cluster.trust requires the kube-system UID")
	}
	cp, assigned := 0, 0
	seen := map[string]bool{}
	for _, name := range c.Names() {
		m := c.Machines[name]
		if !Name(name) {
			return errors.New("invalid machine name, expected a short DNS label")
		}
		if err := m.validate(draft && c.GitOps != nil && (t == (Trust{}) || c.waiting(name))); err != nil {
			return fmt.Errorf("machines.%s.%w", name, err)
		}
		if m.Role != "" {
			assigned++
		}
		if m.Role == "controlplane" {
			cp++
		}
		hostname := m.NodeHostname(name)
		if !Name(hostname) || seen[hostname] {
			return errors.New("invalid or duplicate node hostname")
		}
		seen[hostname] = true
		if p := m.Provisioning; p != nil {
			if seen[p.Address] {
				return fmt.Errorf("machines.%s reuses a provisioning address", name)
			}
			seen[p.Address] = true
		}
		for _, id := range []string{m.Identity.UUID, m.Identity.MAC} {
			if id == "" {
				continue
			}
			if seen[id] {
				return fmt.Errorf("machines.%s reuses a UUID or MAC", name)
			}
			seen[id] = true
		}
	}
	if cp == 0 && !(draft && t == (Trust{}) && assigned == 0) {
		return errors.New("expected at least one control plane")
	}
	for name, id := range c.Retired {
		_, active := c.Machines[name]
		if !Name(name) || active || !UUID(id) || seen[id] {
			return errors.New("retired must identify distinct inactive machines by name and UUID")
		}
		seen[id] = true
	}
	if c.Tunnel != nil {
		if err := c.Tunnel.validate(c, draft); err != nil {
			return err
		}
	}
	if err := c.validateApplications(); err != nil {
		return err
	}
	if err := c.validateApplicationAPIs(); err != nil {
		return err
	}
	if err := c.validatePermissions(); err != nil {
		return err
	}
	return c.validateUpdatePolicies()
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
