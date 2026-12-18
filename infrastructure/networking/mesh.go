// Package networking renders a Talos v1.14 strategic merge patch for a
// single WireGuard hub and NAT-capable spokes. A spoke reaches another
// spoke through the hub. Each endpoint has a host route and a single /32
// source identity at the hub. Forwarding and upstream anti-spoofing must
// be verified separately. Rendered patches contain one private key.
package networking

import (
	"bytes"
	"crypto/ecdh"
	"encoding/base64"
	"errors"
	"net/netip"
	"regexp"

	"github.com/theking90000/chomage/configuration/intent"
)

const (
	tunnelLink = "wg0"
	defaultMTU = 1420
	// MinimumIPv4MTU accommodates a full wg0 packet on the installer's
	// physical uplink plus IPv4 (20), UDP (8) and WireGuard (32) bytes.
	MinimumIPv4MTU     = defaultMTU + 20 + 8 + 32
	defaultOverlayPort = 4789 // Talos v1.14.8 generated Flannel VXLAN default.
)

var (
	nodeName = regexp.MustCompile(`^[a-z]([a-z0-9-]{0,61}[a-z0-9])?$`)
	linkName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,14}$`)
	errKey   = errors.New("invalid or mismatched WireGuard key")
	private  = []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("172.16.0.0/12"),
		netip.MustParsePrefix("192.168.0.0/16"), netip.MustParsePrefix("fc00::/7"),
	}
)

// Node has one physical uplink. Static prefixes include the local host
// address, e.g. 192.0.2.10/24. Zero-value IPv6 disables static IPv6 here.
type Node struct {
	Link               string
	DHCP4              bool
	IPv4, IPv6         netip.Prefix
	Gateway4, Gateway6 netip.Addr
	Resolvers          []netip.Addr
	Tunnel             netip.Addr
	PublicKey          string
	ControlPlane       bool
}

// Mesh has a single public UDP endpoint. AdminCIDRs authorize Talos
// management on control planes. AdminAPI also grants these hosts Kubernetes
// API access and requires individual /32 or /128 addresses. APICIDRs add
// private Kubernetes API sources. PodCIDRs grant only API access.
// Without Operator, TransportCIDRs enumerate sources seen by the hub after
// NAT and must be empty until the first spoke. With a portable Operator,
// only the hub's WireGuard UDP port accepts all IPv4 sources. The operator
// has a dedicated /32 for the two APIs and is never a node or a spoke route.
// Zero OverlayPort and MTU select 4789 and 1420.
type Mesh struct {
	Hub                                            string
	Endpoint                                       netip.AddrPort
	Nodes                                          map[string]Node
	AdminCIDRs, APICIDRs, PodCIDRs, TransportCIDRs []netip.Prefix
	AdminAPI                                       bool
	OverlayPort, MTU                               uint16
	Operator                                       *intent.TunnelPeer
}

// PublicKey derives a canonical WireGuard public key. The caller supplies
// 32 raw secret bytes and retains responsibility for their custody.
func PublicKey(privateKey []byte) (string, error) {
	if len(privateKey) != 32 || bytes.Equal(privateKey, make([]byte, 32)) {
		return "", errKey
	}
	key, err := ecdh.X25519().NewPrivateKey(privateKey)
	if err != nil {
		return "", errKey
	}
	return base64.StdEncoding.EncodeToString(key.PublicKey().Bytes()), nil
}

func unicast(a netip.Addr) bool {
	return a.IsGlobalUnicast() && !a.Is4In6() && a.Zone() == ""
}

func privatePrefix(p netip.Prefix) bool {
	for _, network := range private {
		if network.Bits() <= p.Bits() && network.Contains(p.Addr()) {
			return true
		}
	}
	return false
}

func (m Mesh) overlay() uint16 {
	if m.OverlayPort != 0 {
		return m.OverlayPort
	}
	return defaultOverlayPort
}

func (m Mesh) mtu() uint16 {
	if m.MTU != 0 {
		return m.MTU
	}
	return defaultMTU
}

func validStatic(host netip.Prefix, gateway netip.Addr, v4 bool) bool {
	a := host.Addr()
	if !host.IsValid() || host.Bits() <= 0 || !unicast(a) || a.Is4() != v4 || a == gateway ||
		gateway.Is4() != v4 || gateway.Zone() != "" || (!unicast(gateway) && !gateway.IsLinkLocalUnicast()) {
		return false
	}
	// A conventional IPv4 subnet reserves the network and broadcast
	// addresses. Point-to-point (/31) and single-host (/32) links do not.
	if v4 && host.Bits() < 31 {
		network := host.Masked().Addr()
		if a == network || !host.Contains(a.Next()) {
			return false
		}
		if host.Contains(gateway) && (gateway == network || !host.Contains(gateway.Next())) {
			return false
		}
	}
	return true
}

func (n Node) validLink() bool {
	if !linkName.MatchString(n.Link) || n.Link == "lo" || n.Link == tunnelLink || n.Link == "kubespan" || n.Link == "siderolink" {
		return false
	}
	if n.DHCP4 {
		if n.IPv4 != (netip.Prefix{}) || n.Gateway4.IsValid() {
			return false
		}
	} else if !validStatic(n.IPv4, n.Gateway4, true) {
		return false
	}
	if n.IPv6 != (netip.Prefix{}) || n.Gateway6.IsValid() {
		if !validStatic(n.IPv6, n.Gateway6, false) {
			return false
		}
	}
	if len(n.Resolvers) > 8 {
		return false
	}
	seen := map[netip.Addr]bool{}
	for _, r := range n.Resolvers {
		if !unicast(r) || seen[r] || (r.Is6() && !n.IPv6.IsValid()) {
			return false
		}
		seen[r] = true
	}
	return true
}

func validSources(prefixes []netip.Prefix, privateOnly, hostOnly bool) bool {
	if len(prefixes) > 128 {
		return false
	}
	for i, p := range prefixes {
		if !p.IsValid() || p != p.Masked() || p.Bits() <= 0 || !unicast(p.Addr()) {
			return false
		}
		if !privatePrefix(p) && (privateOnly || (hostOnly && !p.IsSingleIP())) {
			return false
		}
		for _, other := range prefixes[:i] {
			if p.Overlaps(other) {
				return false
			}
		}
	}
	return true
}

func (n Node) checkTunnelAddress(a netip.Addr) error {
	if n.IPv4.Contains(a) || n.Gateway4 == a {
		return errors.New("tunnel address overlaps physical networking")
	}
	for _, r := range n.Resolvers {
		if r == a {
			return errors.New("tunnel address overlaps an uplink resolver")
		}
	}
	return nil
}

// The signed Tunnel owns the address pool. Require the selected operator
// lease and both APIs to agree exactly before enabling a roaming endpoint.
func (m Mesh) validateOperator() error {
	op := m.Operator
	if !intent.TransportSource(m.Endpoint.Addr().String()) || len(m.TransportCIDRs) != 0 {
		return errors.New("a portable operator requires a public IPv4 hub without transport source restrictions")
	}
	if !m.AdminAPI || len(m.AdminCIDRs) != 1 || len(m.APICIDRs) != 0 ||
		len(m.PodCIDRs) != 1 || m.PodCIDRs[0] != netip.MustParsePrefix("10.244.0.0/16") {
		return errors.New("operator access requires one administrator, the cluster pod range and no other API sources")
	}
	a := m.AdminCIDRs[0].Addr()
	if !a.Is4() || !a.IsPrivate() || m.AdminCIDRs[0].Bits() != 32 || op.Address != a.String() ||
		op.Source != "" || !intent.TunnelKey(op.PublicKey) {
		return errors.New("expected an independent operator public key and private IPv4 host address without a source")
	}
	for name, n := range m.Nodes {
		if n.ControlPlane != (name == m.Hub) {
			return errors.New("operator access requires the hub to be the only control plane")
		}
		if n.PublicKey == op.PublicKey {
			return errKey
		}
		if err := n.checkTunnelAddress(a); err != nil {
			return err
		}
	}
	return nil
}

// Validate checks the whole topology without a private key or any I/O.
// It cannot attest to reachability, forwarding or the real packet source.
func (m Mesh) Validate() error {
	hub, ok := m.Nodes[m.Hub]
	if !ok || len(m.Nodes) > 256 {
		return errors.New("expected a named hub and between 1 and 256 mesh nodes")
	}
	if m.Operator != nil {
		if err := m.validateOperator(); err != nil {
			return err
		}
	} else if len(m.Nodes) == 1 {
		if !hub.ControlPlane || len(m.TransportCIDRs) != 0 {
			return errors.New("a lone hub must be a control plane with no transport sources")
		}
	} else if len(m.TransportCIDRs) == 0 {
		return errors.New("WireGuard transport sources are required for a hub with spokes")
	}
	endpoint := m.Endpoint.Addr()
	if !unicast(endpoint) || endpoint.IsPrivate() || !intent.TunnelUDPPort(int(m.Endpoint.Port())) || !intent.TunnelUDPPort(int(m.overlay())) || m.Endpoint.Port() == m.overlay() || m.mtu() < 1280 || m.mtu() > 1420 {
		return errors.New("expected a public hub IP, distinct UDP ports and a WireGuard MTU between 1280 and 1420")
	}
	if len(m.AdminCIDRs) == 0 || !validSources(m.AdminCIDRs, false, true) || !validSources(m.APICIDRs, true, false) ||
		len(m.PodCIDRs) == 0 || !validSources(m.PodCIDRs, true, false) || !validSources(m.TransportCIDRs, false, false) {
		return errors.New("expected canonical scoped administration, API, pod and WireGuard transport sources")
	}
	if m.AdminAPI {
		for _, p := range m.AdminCIDRs {
			if !p.IsSingleIP() {
				return errors.New("administrator access to the Kubernetes API requires individual host addresses")
			}
		}
	}
	for _, p := range m.TransportCIDRs {
		if p.Addr().Is4() != endpoint.Is4() {
			return errors.New("hub transport sources must match the endpoint address family")
		}
	}
	for _, p := range m.PodCIDRs {
		for _, n := range m.Nodes {
			if p.Overlaps(n.IPv4) || p.Overlaps(n.IPv6) || p.Contains(n.Gateway4) || p.Contains(n.Gateway6) {
				return errors.New("pod addressing must not overlap a physical link")
			}
		}
		for _, sources := range [][]netip.Prefix{m.AdminCIDRs, m.APICIDRs, m.TransportCIDRs} {
			for _, source := range sources {
				if p.Overlaps(source) {
					return errors.New("keep pod and management or transport sources separate")
				}
			}
		}
	}
	keys := map[string]bool{}
	tunnels := map[netip.Addr]bool{}
	controlPlane := false
	for name, n := range m.Nodes {
		if !nodeName.MatchString(name) || !n.validLink() || endpoint.Is6() && !n.IPv6.IsValid() {
			return errors.New("invalid node name, uplink, gateway or resolver")
		}
		if name != m.Hub && (n.IPv4.Addr() == endpoint || n.IPv6.Addr() == endpoint) {
			return errors.New("a worker cannot reach a hub at its own address")
		}
		if !n.Tunnel.Is4() || !n.Tunnel.IsPrivate() || tunnels[n.Tunnel] {
			return errors.New("unique private IPv4 tunnel addresses required")
		}
		if !intent.TunnelKey(n.PublicKey) || keys[n.PublicKey] {
			return errKey
		}
		keys[n.PublicKey] = true
		tunnels[n.Tunnel] = true
		controlPlane = controlPlane || n.ControlPlane
	}
	if !controlPlane {
		return errors.New("a control plane is required for the management policy")
	}
	for a := range tunnels {
		for _, n := range m.Nodes {
			if err := n.checkTunnelAddress(a); err != nil {
				return err
			}
		}
		for _, sources := range [][]netip.Prefix{m.PodCIDRs, m.AdminCIDRs, m.APICIDRs, m.TransportCIDRs} {
			for _, p := range sources {
				if p.Contains(a) {
					return errors.New("tunnel identities must be distinct from separately authorized sources")
				}
			}
		}
	}
	return nil
}
