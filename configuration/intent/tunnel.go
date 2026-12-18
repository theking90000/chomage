package intent

import (
	"bytes"
	"crypto/ecdh"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"net/netip"
)

// Tunnel is an optional cluster network. It never changes the address used
// to authenticate the initial SSH connection or the management endpoint.
type Tunnel struct {
	Name     string                `yaml:"-"`
	Hub      string                `yaml:"hub"`
	Endpoint string                `yaml:"endpoint"`
	Subnet   string                `yaml:"subnet"`
	Peers    map[string]TunnelPeer `yaml:"peers,omitempty"`
}

// Peer assignments are written once by enrollment. They are public facts
// checked against the encrypted Keyring before using a machine credential.
type TunnelPeer struct {
	Address   string `yaml:"address"`
	PublicKey string `yaml:"publicKey"`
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
	if err != nil || !p.Addr().Is4() || p != p.Masked() || p.String() != t.Subnet || !p.Addr().IsPrivate() ||
		p.Bits() > 30 || p.Overlaps(clusterPods) || p.Overlaps(clusterServices) {
		return netip.Prefix{}, errors.New("Tunnel subnet must be a canonical private IPv4 network disjoint from pods and services, with at least two host addresses")
	}
	// A private start address alone does not guarantee a private range.
	if p.Addr().As4()[0] == 172 && p.Bits() < 12 || p.Addr().As4()[0] == 192 && p.Bits() < 16 || p.Bits() < 8 {
		return netip.Prefix{}, errors.New("Tunnel subnet must fit entirely inside one private network")
	}
	return p, nil
}

func (t Tunnel) validate(c Config) error {
	if !Name(t.Name) || c.GitOps == nil || c.Machines[t.Hub].Role != "controlplane" || len(c.ControlPlanes()) != 1 {
		return errors.New("Tunnel requires one named control plane hub and an instance repository")
	}
	ep, err := netip.ParseAddrPort(t.Endpoint)
	if err != nil || !ep.Addr().Is4() || !ep.Addr().IsGlobalUnicast() || ep.Addr().IsPrivate() ||
		sharedTransport.Contains(ep.Addr()) || ep.Port() == 0 || ep.Port() == 4789 || ep.String() != t.Endpoint {
		return errors.New("Tunnel endpoint requires a canonical public IPv4 address and UDP port distinct from the overlay")
	}
	p, err := t.subnet()
	if err != nil {
		return err
	}
	if len(c.Machines) > 256 || len(c.Machines) > (1<<(32-p.Bits()))-2 {
		return errors.New("Tunnel has insufficient space for the declared machines")
	}
	for name, m := range c.Machines {
		host, err := netip.ParseAddr(m.Address)
		if err != nil || !host.Is4() || p.Contains(host) || clusterPods.Contains(host) || clusterServices.Contains(host) {
			return fmt.Errorf("machine %s needs a management IPv4 address outside the cluster networks", name)
		}
		if m.Provisioning != nil && m.Provisioning.AdminIPv4 != "" {
			source, e := netip.ParsePrefix(m.Provisioning.AdminIPv4)
			if e != nil || source.Overlaps(p) || source.Overlaps(clusterPods) || source.Overlaps(clusterServices) {
				return fmt.Errorf("machine %s has an administration source overlapping cluster networking", name)
			}
		}
	}
	if c.Cluster.Trust == (Trust{}) {
		if t.Peers != nil {
			return errors.New("omit Tunnel peers before verified enrollment")
		}
		return nil
	}
	if len(t.Peers) != len(c.Machines) {
		return errors.New("Tunnel membership differs from the enrolled machines")
	}
	addresses, keys := map[netip.Addr]bool{}, map[string]bool{}
	for name, peer := range t.Peers {
		ip, err := netip.ParseAddr(peer.Address)
		_, exists := c.Machines[name]
		if !exists || err != nil || !p.Contains(ip) || ip == p.Addr() || !p.Contains(ip.Next()) || addresses[ip] ||
			!TunnelKey(peer.PublicKey) || keys[peer.PublicKey] {
			return errors.New("Tunnel peers need unique assigned host addresses and public keys for enrolled machines")
		}
		addresses[ip], keys[peer.PublicKey] = true, true
	}
	return nil
}

// WithPeer allocates a stable host address without reordering earlier
// assignments. It never mutates the inventory reviewed before an approval.
func (t Tunnel) WithPeer(name, publicKey string) (*Tunnel, error) {
	p, err := t.subnet()
	if err != nil {
		return nil, err
	}
	if _, ok := t.Peers[name]; ok || !Name(name) || !TunnelKey(publicKey) || len(t.Peers) >= 256 {
		return nil, errors.New("invalid or already enrolled tunnel peer")
	}
	taken := map[string]bool{}
	for _, v := range t.Peers {
		if v.PublicKey == publicKey {
			return nil, errors.New("Tunnel peers require distinct keys")
		}
		taken[v.Address] = true
	}
	for ip := p.Addr().Next(); p.Contains(ip.Next()); ip = ip.Next() {
		if !taken[ip.String()] {
			t.Peers = maps.Clone(t.Peers)
			if t.Peers == nil {
				t.Peers = make(map[string]TunnelPeer)
			}
			t.Peers[name] = TunnelPeer{Address: ip.String(), PublicKey: publicKey}
			return &t, nil
		}
	}
	return nil, errors.New("Tunnel has no free address")
}
