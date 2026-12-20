package intent

import (
	"bytes"
	"crypto/ecdh"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
)

// ResolvedNetwork is the in-memory WireGuard configuration derived from
// Network and NetworkMember declarations. Peers contains only active nodes.
type ResolvedNetwork struct {
	Name     string
	Subnet   string
	Members  Topology
	Peers    map[string]WireGuardPeer
	External map[string]string // Address to public key, without node permissions.

	// Only the management network has a recovery peer and API gateway.
	Operator      *WireGuardPeer
	ControlPlanes map[string]bool
	Hub           string
	Endpoint      string
	// Keep outbound listen ports stable when switching gateways.
	DefaultEndpoint string
}

// RecoveryEndpoint reports whether the workstation can dial a node directly.
func (t *ResolvedNetwork) RecoveryEndpoint(name string) bool {
	return t != nil && t.Operator != nil && (name == t.Hub ||
		t.ControlPlanes[name] && t.Members[t.Peers[name].Address].Endpoint != "")
}

// HasManagementPeer checks that the recovery gateway has an explicit endpoint.
func (t *ResolvedNetwork) HasManagementPeer() bool {
	if t == nil || t.Operator == nil || t.Endpoint == "" {
		return false
	}
	address := t.Peers[t.Hub].Address
	m := t.Members[address]
	return address != "" && m.Address == address && m.Endpoint == t.Endpoint
}

// The Kubernetes interface stays wg0. Other names are stable across
// membership changes and fit Linux's 15-byte interface name limit.
func (t ResolvedNetwork) LinkName() string {
	if t.Hub != "" {
		return "wg0"
	}
	sum := sha256.Sum256([]byte(t.Name))
	return fmt.Sprintf("cwg%x", sum[:6])
}

var additionalLink = regexp.MustCompile("^cwg[0-9a-f]{12}$")

func AdditionalLink(name string) bool { return additionalLink.MatchString(name) }

// WireGuardPeer binds one private host address to a public key.
type WireGuardPeer struct {
	Address   string
	PublicKey string
}

var (
	clusterPods     = netip.MustParsePrefix("10.244.0.0/16")
	clusterServices = netip.MustParsePrefix("10.96.0.0/12")
	sharedTransport = netip.MustParsePrefix("100.64.0.0/10")
)

// TunnelKey validates a canonical WireGuard public key without using any
// private enrollment material.
func TunnelKey(value string) bool {
	if len(value) != 44 {
		return false
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(value)
	if err != nil || len(raw) != 32 || base64.StdEncoding.EncodeToString(raw) != value || raw[31]&128 != 0 {
		return false
	}
	curve := ecdh.X25519()
	peer, err := curve.NewPublicKey(raw)
	if err != nil {
		return false
	}
	// The standard library rejects low-order points at ECDH time. This
	// public validation probe never uses the operator's private key.
	probe, err := curve.NewPrivateKey(bytes.Repeat([]byte{1}, 32))
	if err != nil {
		return false
	}
	_, err = probe.ECDH(peer)
	return err == nil
}

// NodeAddress is the Kubernetes node and etcd address. Missing tunnel
// assignments fail closed. They must never fall back to a public locator.
func (c Config) NodeAddress(name string) string {
	if c.Tunnel != nil {
		return c.Tunnel.Peers[name].Address
	}
	return c.Machines[name].Address
}

func parseSubnet(subnet string) (netip.Prefix, error) {
	p, err := netip.ParsePrefix(subnet)
	if err != nil || p.String() != subnet || !RoutedPrefix(p) || p.Bits() > 30 {
		return netip.Prefix{}, errors.New("Network subnet must be a canonical private IPv4 network disjoint from pods and services, with at least two host addresses")
	}
	return p, nil
}

// OperatorAddress reserves the highest usable host for private recovery.
func (t ResolvedNetwork) OperatorAddress() (string, error) {
	p, err := parseSubnet(t.Subnet)
	if err != nil {
		return "", err
	}
	return highestHost(p).String(), nil
}

func highestHost(p netip.Prefix) netip.Addr {
	raw := p.Addr().As4()
	hosts := uint32(1) << (32 - p.Bits())
	binary.BigEndian.PutUint32(raw[:], binary.BigEndian.Uint32(raw[:])+hosts-2)
	return netip.AddrFrom4(raw)
}

// TunnelUDPPort excludes Talos Host DNS and DHCPv4 client sockets.
// The WireGuard and overlay listeners must also use distinct ports.
func TunnelUDPPort(port int) bool {
	return port > 0 && port <= 65535 && port != 53 && port != 68
}

// Overlaps reports conflicts with any of the cluster's private IPv4
// networks. Invalid inputs are unsafe. Callers handle default routes
// separately because they cover every destination by design.
func (t ResolvedNetwork) Overlaps(prefix netip.Prefix) bool {
	pool, err := parseSubnet(t.Subnet)
	return err != nil || !prefix.IsValid() || prefix.Addr().Is4In6() ||
		prefix.Overlaps(pool) || prefix.Overlaps(clusterPods) || prefix.Overlaps(clusterServices)
}

// TransportSource accepts a canonical public IPv4 WireGuard address.
func TransportSource(raw string) bool {
	a, err := netip.ParseAddr(raw)
	return err == nil && a.Is4() && a.IsGlobalUnicast() && !a.IsPrivate() &&
		!sharedTransport.Contains(a) && a.As4()[0] != 0 && a.As4()[0] < 240 && a.String() == raw
}

// validate checks a management network after selecting the active machines.
func (t ResolvedNetwork) validate(c Config, draft bool) error {
	if !Name(t.Name) || c.GitOps == nil || c.Machines[t.Hub].Role != "controlplane" || !t.HasManagementPeer() {
		return errors.New("management network requires a control plane gateway, recovery peer and instance repository")
	}
	ep, err := netip.ParseAddrPort(t.Endpoint)
	if err != nil || !TransportSource(ep.Addr().String()) || !TunnelUDPPort(int(ep.Port())) || ep.Port() == 4789 || ep.String() != t.Endpoint {
		return errors.New("management endpoint requires a canonical public IPv4 address and UDP port outside DNS (53), DHCP (68) and VXLAN (4789)")
	}
	p, err := parseSubnet(t.Subnet)
	if err != nil {
		return err
	}
	if len(c.Machines) > 256 || len(c.Machines)+len(t.External)+1 > (1<<(32-p.Bits()))-2 {
		return errors.New("management network has insufficient space for the machines and reserved addresses")
	}
	for name, m := range c.Machines {
		if m.Address != "" {
			host, err := netip.ParseAddr(m.Address)
			if err != nil || !host.Is4() || t.Overlaps(netip.PrefixFrom(host, 32)) {
				return fmt.Errorf("machine %s needs an uplink IPv4 address outside the cluster networks", name)
			}
			if name != t.Hub && host == ep.Addr() {
				return fmt.Errorf("machine %s would send WireGuard traffic to its own address", name)
			}
		}
		if m.Provisioning != nil && m.Provisioning.AdminIPv4 != "" {
			source, e := netip.ParsePrefix(m.Provisioning.AdminIPv4)
			if e != nil || t.Overlaps(source) {
				return fmt.Errorf("machine %s has an administration source overlapping cluster networking", name)
			}
		}
		if _, ok := t.Peers[name]; !ok && !(draft && c.waiting(name)) {
			return errors.New("management network is missing a machine assignment")
		}
	}
	ip := highestHost(p)
	if t.Operator.Address != ip.String() || !TunnelKey(t.Operator.PublicKey) {
		return errors.New("recovery requires the highest usable host address and an independent public key")
	}
	addresses := map[netip.Addr]bool{ip: true}
	keys := map[string]bool{t.Operator.PublicKey: true}
	for address, key := range t.External {
		ip, err := netip.ParseAddr(address)
		if err != nil || t.Members[address].Address != address || !p.Contains(ip) || ip == p.Addr() || !p.Contains(ip.Next()) || addresses[ip] || keys[key] || !TunnelKey(key) {
			return errors.New("invalid or duplicate external WireGuard peer")
		}
		addresses[ip], keys[key] = true, true
	}
	for name, peer := range t.Peers {
		ip, err := netip.ParseAddr(peer.Address)
		_, exists := c.Machines[name]
		if t.Members[peer.Address].Address != peer.Address {
			return errors.New("managed WireGuard peer requires a matching NetworkMember")
		}
		if !exists || err != nil || !p.Contains(ip) || ip == p.Addr() || !p.Contains(ip.Next()) || addresses[ip] ||
			!TunnelKey(peer.PublicKey) || keys[peer.PublicKey] {
			return errors.New("WireGuard peers need unique assigned host addresses and public keys for enrolled machines")
		}
		addresses[ip], keys[peer.PublicKey] = true, true
	}
	return nil
}
