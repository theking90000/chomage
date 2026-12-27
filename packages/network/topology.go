// Package network derives a WireGuard topology for each declared member.
package network

import (
	"bytes"
	"crypto/ecdh"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"slices"
)

// Member is the public identity declared in NetworkMember.spec.
type Member struct {
	Network   string `json:"network"`
	Address   string `json:"address"`
	PublicKey string `json:"publicKey"`
	Endpoint  string `json:"endpoint,omitempty"`
	Relay     bool   `json:"relay,omitempty"`
}

type Status struct {
	Topology Topology `json:"topology"`
}

// Topology describes the desired WireGuard configuration from one member's perspective.
type Topology struct {
	Address string `json:"address"`
	Peers   []Peer `json:"peers"`
}

type Peer struct {
	PublicKey  string   `json:"publicKey"`
	Endpoint   string   `json:"endpoint,omitempty"`
	AllowedIPs []string `json:"allowedIPs"`
}

// Check the public input with a fixed X25519 probe. No member secret is needed.
func validKey(key string) bool {
	raw, err := base64.StdEncoding.Strict().DecodeString(key)
	if err != nil || len(raw) != 32 || raw[31]&128 != 0 || base64.StdEncoding.EncodeToString(raw) != key {
		return false
	}
	curve := ecdh.X25519()
	peer, err := curve.NewPublicKey(raw)
	if err != nil {
		return false
	}
	probe, err := curve.NewPrivateKey(bytes.Repeat([]byte{1}, 32))
	if err != nil {
		return false
	}
	_, err = probe.ECDH(peer)
	return err == nil
}

func privateSubnet(p netip.Prefix) bool {
	if !p.Addr().Is4() || p != p.Masked() || p.Bits() > 30 {
		return false
	}
	for _, block := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"} {
		b := netip.MustParsePrefix(block)
		if b.Bits() <= p.Bits() && b.Contains(p.Addr()) {
			return true
		}
	}
	return false
}

type routing struct {
	subnet  netip.Prefix
	members map[string]Member
	order   []string // Member names in numeric address order.
	relay   string
}

// Validate the entire network before deriving even one member's view.
func plan(subnet string, members map[string]Member) (routing, error) {
	pool, err := netip.ParsePrefix(subnet)
	if err != nil || !privateSubnet(pool) || pool.String() != subnet {
		return routing{}, errors.New("expected a canonical private IPv4 subnet with usable hosts")
	}
	addresses := map[netip.Addr]string{}
	keys, endpoints := map[string]string{}, map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(members)) {
		m := members[name]
		ip, err := netip.ParseAddr(m.Address)
		if err != nil || !pool.Contains(ip) || ip == pool.Addr() || !pool.Contains(ip.Next()) {
			return routing{}, fmt.Errorf("%s: unusable address in %s", name, subnet)
		}
		if other, ok := addresses[ip]; ok {
			return routing{}, fmt.Errorf("%s and %s share address %s", other, name, ip)
		}
		if !validKey(m.PublicKey) {
			return routing{}, fmt.Errorf("%s: invalid WireGuard public key", name)
		}
		if other, ok := keys[m.PublicKey]; ok {
			return routing{}, fmt.Errorf("%s and %s share a WireGuard public key", other, name)
		}
		addresses[ip], keys[m.PublicKey] = name, name
		if m.Endpoint == "" {
			if m.Relay {
				return routing{}, fmt.Errorf("%s: a relay needs an endpoint", name)
			}
			continue
		}
		ep, err := netip.ParseAddrPort(m.Endpoint)
		if err != nil || !ep.Addr().Is4() || !ep.Addr().IsGlobalUnicast() || ep.Port() == 0 ||
			ep.String() != m.Endpoint || pool.Contains(ep.Addr()) {
			return routing{}, fmt.Errorf("%s: expected an IPv4 endpoint outside %s with a nonzero port", name, subnet)
		}
		if other, ok := endpoints[m.Endpoint]; ok {
			return routing{}, fmt.Errorf("%s and %s share endpoint %s", other, name, m.Endpoint)
		}
		endpoints[m.Endpoint] = name
	}

	r := routing{subnet: pool, members: members}
	for _, addr := range slices.SortedFunc(maps.Keys(addresses), netip.Addr.Compare) {
		name := addresses[addr]
		r.order = append(r.order, name)
		if members[name].Relay && r.relay == "" {
			r.relay = name
		}
	}
	if len(members)-len(endpoints) > 1 && r.relay == "" {
		return routing{}, errors.New("two outbound-only members need a relay with an endpoint")
	}
	return r, nil
}

// Assign each remote /32 exactly once. Two outbound-only members route
// through the same relay. Either end having an endpoint makes a pair direct.
func (r routing) topology(name string) Topology {
	local := r.members[name]
	routes := map[string][]string{}
	for _, dst := range r.order {
		if dst == name {
			continue
		}
		peer := dst
		if local.Endpoint == "" && r.members[dst].Endpoint == "" {
			peer = r.relay
		}
		routes[peer] = append(routes[peer], r.members[dst].Address+"/32")
	}

	view := Topology{Address: local.Address + "/32", Peers: []Peer{}}
	for _, next := range r.order {
		if ips := routes[next]; len(ips) != 0 {
			m := r.members[next]
			view.Peers = append(view.Peers, Peer{PublicKey: m.PublicKey, Endpoint: m.Endpoint, AllowedIPs: ips})
		}
	}
	return view
}
