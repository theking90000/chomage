package coreapi

import (
	"errors"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"regexp"
	"slices"

	"golang.org/x/crypto/ssh"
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

var diskRE = regexp.MustCompile(`^/dev/((sd|vd|xvd)[a-z]{1,3}|nvme[0-9]+n[1-9][0-9]*|mmcblk[0-9]+)$`)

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

func (m Machine) Validate(discover bool) error {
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

// MatchesDiscovery is checked both on discovery and immediately before
// preparing installation. Supplied facts are constraints, never suggestions.
func (request Machine) MatchesDiscovery(name string, actual Machine) bool {
	p, got := request.Provisioning, actual.Provisioning
	if p == nil || got == nil || got.HostKey == "" || got.Link == "" || got.AdminIPv4 == "" ||
		actual.NeedsDiscovery() || request.Role != actual.Role ||
		!request.NeedsDiscovery() && request.Identity != actual.Identity ||
		actual.Address != p.Address || got.Address != p.Address {
		return false
	}
	host := request.NodeHostname(name)
	if actual.Hostname != host || request.Arch != "" && actual.Arch != request.Arch || request.Firmware != "" && actual.Firmware != request.Firmware {
		return false
	}
	port := p.Port
	if port == 0 {
		port = 22
	}
	user := p.User
	if user == "" {
		user = "debian"
	}
	return got.User == user && got.Port == port && (p.HostKey == "" || p.HostKey == got.HostKey) &&
		(p.Link == "" || p.Link == got.Link) && (p.AdminIPv4 == "" || p.AdminIPv4 == got.AdminIPv4)
}

// ValidateMachines checks the complete inventory, including retired identities.
// The caller identifies which declarations are eligible for discovery.
func ValidateMachines(machines map[string]Machine, retired map[string]string, unbound bool, discover func(string) bool) error {
	cp, assigned := 0, 0
	seen := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(machines)) {
		m := machines[name]
		if !Name(name) {
			return errors.New("invalid machine name, expected a short DNS label")
		}
		if err := m.Validate(discover(name)); err != nil {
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
	if cp == 0 && !(unbound && assigned == 0) {
		return errors.New("expected at least one control plane")
	}
	for name, id := range retired {
		_, active := machines[name]
		if !Name(name) || active || !UUID(id) || seen[id] {
			return errors.New("retired must identify distinct inactive machines by name and UUID")
		}
		seen[id] = true
	}
	return nil
}
