package intent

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
)

// Tunnel is an optional cluster network. It never changes the address used
// to authenticate the initial SSH connection.
type Tunnel struct {
	Name     string                `yaml:"-"`
	Hub      string                `yaml:"hub"`
	Endpoint string                `yaml:"endpoint"`
	Subnet   string                `yaml:"subnet"`
	Peers    map[string]TunnelPeer `yaml:"peers,omitempty"`
	// Hub and Endpoint identify the private API gateway for recovery.
	// Ordinary peer routing follows the NetworkMember declarations.
	Members Topology `yaml:"-" json:"-"`
	// External peers never receive node permissions.
	External map[string]string `yaml:"-" json:"-"`
	// Operator is independent of the machine inventory. Omission preserves
	// the authenticated JSON encoding of previously enrolled Tunnels.
	Operator *TunnelPeer `yaml:"operator,omitempty" json:",omitempty"`
}

// The Kubernetes interface stays wg0. Other names are stable across
// membership changes and fit Linux's 15-byte interface name limit.
func (t Tunnel) LinkName() string {
	if t.Hub != "" || t.Members == nil {
		return "wg0"
	}
	sum := sha256.Sum256([]byte(t.Name))
	return fmt.Sprintf("cwg%x", sum[:6])
}

var additionalLink = regexp.MustCompile("^cwg[0-9a-f]{12}$")

func AdditionalLink(name string) bool { return additionalLink.MatchString(name) }

// Peer assignments are desired addresses and public identities. They are
// independent of which hosts are currently installed or reachable.
type TunnelPeer struct {
	Address   string `yaml:"address"`
	PublicKey string `yaml:"publicKey"`
	// Source pins a fixed egress when the hub uses a restricted UDP allowlist.
	Source string `yaml:"source,omitempty" json:",omitempty"`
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

func (t Tunnel) subnet() (netip.Prefix, error) {
	p, err := netip.ParsePrefix(t.Subnet)
	if err != nil || p.String() != t.Subnet || !RoutedPrefix(p) || p.Bits() > 30 {
		return netip.Prefix{}, errors.New("Tunnel subnet must be a canonical private IPv4 network disjoint from pods and services, with at least two host addresses")
	}
	return p, nil
}

// OperatorAddress previews the highest usable IPv4 host address. Only
// first enrollment assigns this address, never an update to a legacy hub.
func (t Tunnel) OperatorAddress() (string, error) {
	p, err := t.subnet()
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
func (t Tunnel) Overlaps(prefix netip.Prefix) bool {
	pool, err := t.subnet()
	return err != nil || !prefix.IsValid() || prefix.Addr().Is4In6() ||
		prefix.Overlaps(pool) || prefix.Overlaps(clusterPods) || prefix.Overlaps(clusterServices)
}

// TransportSource accepts a canonical public IPv4 WireGuard address.
func TransportSource(raw string) bool {
	a, err := netip.ParseAddr(raw)
	return err == nil && a.Is4() && a.IsGlobalUnicast() && !a.IsPrivate() &&
		!sharedTransport.Contains(a) && a.As4()[0] != 0 && a.As4()[0] < 240 && a.String() == raw
}

func (t Tunnel) validate(c Config, draft bool) error {
	if !Name(t.Name) || c.GitOps == nil || c.Machines[t.Hub].Role != "controlplane" || len(c.ControlPlanes()) != 1 {
		return errors.New("Tunnel requires one named control plane and an instance repository")
	}
	ep, err := netip.ParseAddrPort(t.Endpoint)
	if err != nil || !TransportSource(ep.Addr().String()) || !TunnelUDPPort(int(ep.Port())) || ep.Port() == 4789 || ep.String() != t.Endpoint {
		return errors.New("Tunnel endpoint requires a canonical public IPv4 address and UDP port outside DNS (53), DHCP (68) and VXLAN (4789)")
	}
	p, err := t.subnet()
	if err != nil {
		return err
	}
	fresh := c.Cluster.Trust == (Trust{}) && len(t.Peers) == 0
	need := len(c.Machines) + len(t.External)
	if fresh || t.Operator != nil {
		need++ // Existing Tunnels without an operator keep their full pool.
	}
	if len(c.Machines) > 256 || need > (1<<(32-p.Bits()))-2 {
		return errors.New("Tunnel has insufficient space for the declared machines and reserved addresses")
	}
	for name, m := range c.Machines {
		host, err := netip.ParseAddr(m.Address)
		if err != nil || !host.Is4() || t.Overlaps(netip.PrefixFrom(host, 32)) {
			return fmt.Errorf("machine %s needs a management IPv4 address outside the cluster networks", name)
		}
		if name != t.Hub && host == ep.Addr() {
			return fmt.Errorf("worker %s would send WireGuard traffic to its own address", name)
		}
		if m.Provisioning != nil && m.Provisioning.AdminIPv4 != "" {
			source, e := netip.ParsePrefix(m.Provisioning.AdminIPv4)
			if e != nil || t.Overlaps(source) {
				return fmt.Errorf("machine %s has an administration source overlapping cluster networking", name)
			}
		}
	}
	if fresh {
		if t.Peers != nil || t.Operator != nil {
			return errors.New("a Tunnel operator requires a declared hub peer")
		}
		return nil
	}
	for name := range c.Machines {
		if _, ok := t.Peers[name]; !ok && !(draft && name != t.Hub && (c.Cluster.Trust == (Trust{}) || c.waiting(name))) {
			return errors.New("Tunnel membership differs from declared machines")
		}
	}
	addresses, keys := map[netip.Addr]bool{}, map[string]bool{}
	if operator := t.Operator; operator != nil {
		ip := highestHost(p)
		if operator.Address != ip.String() || operator.Source != "" || !TunnelKey(operator.PublicKey) {
			return errors.New("the enrolled Tunnel operator needs the highest usable host address, an independent public key and no source")
		}
		addresses[ip], keys[operator.PublicKey] = true, true
	}
	for address, key := range t.External {
		ip, err := netip.ParseAddr(address)
		if err != nil || !p.Contains(ip) || ip == p.Addr() || !p.Contains(ip.Next()) || addresses[ip] || keys[key] || !TunnelKey(key) {
			return errors.New("invalid or duplicate external WireGuard peer")
		}
		addresses[ip], keys[key] = true, true
	}
	for name, peer := range t.Peers {
		ip, err := netip.ParseAddr(peer.Address)
		_, exists := c.Machines[name]
		if name == t.Hub && peer.Source != "" || name != t.Hub && !t.validSource(peer.Source) {
			return errors.New("invalid WireGuard source constraint")
		}
		if !exists || err != nil || !p.Contains(ip) || ip == p.Addr() || !p.Contains(ip.Next()) || addresses[ip] ||
			!TunnelKey(peer.PublicKey) || keys[peer.PublicKey] {
			return errors.New("Tunnel peers need unique assigned host addresses and public keys for enrolled machines")
		}
		addresses[ip], keys[peer.PublicKey] = true, true
	}
	return nil
}

// Operator hubs already accept authenticated WireGuard traffic from any
// source. Workers behind NAT can roam just like the operator.
func (t Tunnel) validSource(source string) bool {
	return t.Operator != nil && source == "" || TransportSource(source)
}

// WithPeer allocates a stable host address without reordering earlier
// assignments. It never mutates the inventory reviewed before an approval.
func (t Tunnel) WithPeer(name, publicKey, source string) (*Tunnel, error) {
	if name == t.Hub && (source != "" || t.Peers != nil || t.Operator != nil) || name != t.Hub && (!t.validSource(source) || t.Peers[t.Hub].Address == "") {
		return nil, errors.New("enroll the hub before workers and check the WireGuard source policy")
	}
	if _, ok := t.Peers[name]; ok || !Name(name) || !TunnelKey(publicKey) || len(t.Peers) >= 256 {
		return nil, errors.New("invalid or already enrolled tunnel peer")
	}
	if t.Operator != nil {
		if t.Operator.PublicKey == publicKey {
			return nil, errors.New("Tunnel peers cannot reuse the operator key")
		}
		operator := *t.Operator
		t.Operator = &operator
	}
	for _, v := range t.Peers {
		if v.PublicKey == publicKey {
			return nil, errors.New("Tunnel peers require distinct keys")
		}
	}
	ip, err := t.NextAddress()
	if err != nil {
		return nil, err
	}
	t.Peers = maps.Clone(t.Peers)
	if t.Peers == nil {
		t.Peers = make(map[string]TunnelPeer)
	}
	t.Peers[name] = TunnelPeer{Address: ip, PublicKey: publicKey, Source: source}
	return &t, nil
}

// NextAddress previews the same lease WithPeer would assign without
// allocating keys or changing the Tunnel.
func (t Tunnel) NextAddress() (string, error) {
	p, err := t.subnet()
	if err != nil {
		return "", err
	}
	taken := map[string]bool{}
	if t.Operator != nil {
		taken[t.Operator.Address] = true
	}
	for _, v := range t.Peers {
		taken[v.Address] = true
	}
	for ip := p.Addr().Next(); p.Contains(ip.Next()); ip = ip.Next() {
		if !taken[ip.String()] {
			return ip.String(), nil
		}
	}
	return "", errors.New("Tunnel has no free address")
}
