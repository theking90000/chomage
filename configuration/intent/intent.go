// Package intent is the only input contract of an instance.
package intent

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

const Schema = "chomage/v1"
const MaxDocument = 1 << 20

type Config struct {
	Layout         string             `yaml:"layout,omitempty"`
	Schema         string             `yaml:"schema"`
	Cluster        Cluster            `yaml:"cluster"`
	Machines       map[string]Machine `yaml:"machines,omitempty"`
	Retired        map[string]string  `yaml:"retired,omitempty"` // name -> previous system UUID
	GitOps         *GitOps            `yaml:"gitops,omitempty"`
	Services       map[string]Service `yaml:"services,omitempty"`
	RetireServices []string           `yaml:"retireServices,omitempty"`
}

type Cluster struct {
	Name       string `yaml:"name"`
	Talos      string `yaml:"talos"`
	Kubernetes string `yaml:"kubernetes"`
	Flux       string `yaml:"flux"`
	Trust      Trust  `yaml:"trust,omitempty"`
}

type Trust struct {
	TalosCA      string `yaml:"talosCA"`
	KubernetesCA string `yaml:"kubernetesCA"`
	SystemUID    string `yaml:"systemUID"`
}

type Machine struct {
	Hostname string   `yaml:"hostname,omitempty"`
	Role     string   `yaml:"role"`
	Address  string   `yaml:"address"`
	Arch     string   `yaml:"arch"`
	Firmware string   `yaml:"firmware"`
	Identity Identity `yaml:"identity"`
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

func Decode(r io.Reader) (Config, error) {
	var c Config
	if err := strict(r, &c); err != nil {
		return Config{}, err
	}
	if c.Layout != "" {
		return Config{}, errors.New("resource directories require a complete checkout")
	}
	if err := c.Validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}

func strict(r io.Reader, out any) error {
	b, err := io.ReadAll(io.LimitReader(r, MaxDocument+1))
	if err != nil || len(b) > MaxDocument {
		return errors.New("read error or configuration larger than 1 MiB")
	}
	var tree yaml.Node
	d := yaml.NewDecoder(bytes.NewReader(b))
	if err = d.Decode(&tree); err != nil {
		return badYAML(err)
	}
	if d.Decode(new(yaml.Node)) != io.EOF {
		return errors.New("expected a single YAML document")
	}
	if err = checkTree(&tree, 0); err != nil {
		return err
	}
	d = yaml.NewDecoder(bytes.NewReader(b))
	d.KnownFields(true)
	if err = d.Decode(out); err != nil {
		return badYAML(err)
	}
	return nil
}

func checkTree(node *yaml.Node, depth int) error {
	if node == nil || depth > 32 {
		return errors.New("configuration nesting exceeds the limit")
	}
	if node.Anchor != "" || node.Alias != nil || node.Style&yaml.TaggedStyle != 0 || node.Tag == "!!merge" || node.Tag == "!!null" {
		return fmt.Errorf("line %d, null values, anchors, aliases, merges and tags are forbidden", node.Line)
	}
	for i, c := range node.Content {
		if node.Kind == yaml.MappingNode && i%2 == 0 && c.Tag != "!!str" {
			return fmt.Errorf("line %d, expected a string key", c.Line)
		}
		if err := checkTree(c, depth+1); err != nil {
			return err
		}
	}
	return nil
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
func (m Machine) validate() error {
	if m.Role != "controlplane" && m.Role != "worker" {
		return errors.New("role must be controlplane or worker")
	}
	if !Address(m.Address) {
		return errors.New("address must be a canonical unicast IP")
	}
	if m.Arch != "amd64" && m.Arch != "arm64" {
		return errors.New("arch must be amd64 or arm64")
	}
	if m.Firmware != "uefi" && (m.Firmware != "bios" || m.Arch != "amd64") {
		return errors.New("firmware incompatible with arch")
	}
	id := m.Identity
	if !UUID(id.UUID) {
		return errors.New("identity.uuid is invalid")
	}
	mac, err := net.ParseMAC(id.MAC)
	if err != nil || len(mac) != 6 || mac.String() != id.MAC || mac[0]&1 != 0 || id.MAC == "00:00:00:00:00:00" {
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

func (c Config) validate(draft bool) error {
	if c.Layout != "" && c.Layout != "files" {
		return errors.New("unsupported layout, use files or omit layout for inline instances")
	}
	if c.Schema != Schema {
		return errors.New("expected schema chomage/v1")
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
	if draft && c.Layout == "files" && t == (Trust{}) {
		// Editing an unbound template is safe. Live observation always calls Validate.
	} else if !Digest(t.TalosCA) || !Digest(t.KubernetesCA) || t.TalosCA == t.KubernetesCA || !UUID(t.SystemUID) {
		return errors.New("cluster.trust requires two different SHA-256 fingerprints and the kube-system UID")
	}
	cp := 0
	seen := map[string]bool{}
	for _, name := range c.Names() {
		m := c.Machines[name]
		if !Name(name) {
			return errors.New("invalid machine name, expected a short DNS label")
		}
		if err := m.validate(); err != nil {
			return fmt.Errorf("machines.%s.%w", name, err)
		}
		if m.Role == "controlplane" {
			cp++
		}
		if m.Hostname != "" {
			if !Name(m.Hostname) || seen[m.Hostname] {
				return errors.New("invalid or duplicate node hostname")
			}
			seen[m.Hostname] = true
		}
		for _, id := range []string{m.Address, m.Identity.UUID, m.Identity.MAC} {
			if seen[id] {
				return fmt.Errorf("machines.%s reuses an address, UUID or MAC", name)
			}
			seen[id] = true
		}
	}
	if (cp == 0 || cp%2 == 0) && !(draft && c.Layout == "files" && t == (Trust{}) && len(c.Machines) == 0) {
		return errors.New("expected a positive odd number of control planes")
	}
	for name, id := range c.Retired {
		_, active := c.Machines[name]
		if !Name(name) || active || !UUID(id) || seen[id] {
			return errors.New("retired must identify distinct inactive machines by name and UUID")
		}
		seen[id] = true
	}
	return c.validateServices()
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
