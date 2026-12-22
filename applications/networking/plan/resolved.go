package networkplan

import (
	"bytes"
	"crypto/ecdh"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"regexp"
	"slices"

	"github.com/theking90000/chomage/applications/core/api"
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

// WithPreparedPeer adds only a network assignment to a host's target
// topology. The worker is still outside the authenticated machine set.
func (t ResolvedNetwork) WithPreparedPeer(name string, peer WireGuardPeer) *ResolvedNetwork {
	t.Peers = maps.Clone(t.Peers)
	if t.Peers == nil {
		t.Peers = map[string]WireGuardPeer{}
	}
	t.Peers[name] = peer
	return &t
}

// A waiting worker is a declaration, not a member. Dropping the peer of
// an already identified machine must never turn it into an install target.
func (t *ResolvedNetwork) Waiting(name string, m coreapi.Machine) bool {
	if t == nil || m.Role != "worker" || !m.NeedsDiscovery() {
		return false
	}
	_, assigned := t.Peers[name]
	return !assigned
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

// Validate checks a management network after selecting the active machines.
func (t ResolvedNetwork) Validate(machines map[string]coreapi.Machine, hasRepository, draft bool) error {
	if !coreapi.Name(t.Name) || !hasRepository || machines[t.Hub].Role != "controlplane" || !t.HasManagementPeer() {
		return errors.New("management network requires a control plane gateway, recovery peer and instance repository")
	}
	ep, valid := parseEndpoint(t.Endpoint)
	if !valid {
		return errors.New("management endpoint requires a canonical public IPv4 address and UDP port outside DNS (53), DHCP (68) and VXLAN (4789)")
	}
	p, err := parseSubnet(t.Subnet)
	if err != nil {
		return err
	}
	if len(machines) > 256 || len(machines)+len(t.External)+1 > (1<<(32-p.Bits()))-2 {
		return errors.New("management network has insufficient space for the machines and reserved addresses")
	}
	for _, name := range slices.Sorted(maps.Keys(machines)) {
		m := machines[name]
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
		if _, ok := t.Peers[name]; !ok && !(draft && t.Waiting(name, m)) {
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
	for _, name := range slices.Sorted(maps.Keys(t.Peers)) {
		peer := t.Peers[name]
		ip, err := netip.ParseAddr(peer.Address)
		_, exists := machines[name]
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

// Resolve builds WireGuard interfaces for the active machines. Only the
// selected network supplies Kubernetes addresses and recovery access.
func (c Inputs) Resolve(activeMachines map[string]coreapi.Machine, public map[string]string, keys coreapi.KeySet) (*ResolvedNetwork, map[string]*ResolvedNetwork, error) {
	network := c.Management
	if network == "" {
		return nil, nil, errors.New("private bootstrap requires a Network selected by Cluster.spec.network")
	}
	active := map[string]bool{network: true}
	for _, m := range c.Members {
		if _, ok := activeMachines[m.Machine]; ok {
			active[m.Network] = true
		}
	}
	additional := map[string]*ResolvedNetwork{}
	var management *ResolvedNetwork
	for _, id := range slices.Sorted(maps.Keys(active)) {
		plan, err := c.Plan(id, keys)
		if err != nil {
			return nil, nil, fmt.Errorf("Network %s, %w", id, err)
		}
		t := &ResolvedNetwork{Name: id, Subnet: c.Networks[id].Subnet, Members: plan.Members, Peers: map[string]WireGuardPeer{}, External: map[string]string{}}
		for _, addr := range slices.Sorted(maps.Keys(plan.Members)) {
			m := plan.Members[addr]
			key := public[m.Key]
			if !TunnelKey(key) {
				return nil, nil, fmt.Errorf("invalid WireGuard key for %s", m.Key)
			}
			if _, managed := activeMachines[m.Machine]; !managed {
				t.External[m.Address] = key
				continue
			}
			t.Peers[m.Machine] = WireGuardPeer{Address: m.Address, PublicKey: key}
		}
		if id == network {
			preferred := c.managementEndpoint()
			t.Hub, t.Endpoint = preferred.Machine, preferred.Endpoint
			t.ControlPlanes = map[string]bool{}
			for name, machine := range activeMachines {
				if machine.Role == "controlplane" {
					t.ControlPlanes[name] = true
				}
			}
			management = t
		} else {
			additional[id] = t
		}
	}
	if management.Endpoint == "" {
		return nil, nil, errors.New("private recovery needs a reachable control plane endpoint")
	}
	if len(management.Peers) != len(activeMachines) {
		return nil, nil, errors.New("each cluster member needs a management NetworkMember")
	}
	address, err := management.OperatorAddress()
	if err != nil {
		return nil, nil, err
	}
	management.Operator = &WireGuardPeer{Address: address, PublicKey: public["recovery-wireguard"]}
	return management, additional, nil
}
