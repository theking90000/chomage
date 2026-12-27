// Package network projects a Network into a WireGuard view for each member.
// All inputs are public. No running peers are needed to plan the network.
package network

import (
	"bytes"
	"crypto/ecdh"
	"encoding/base64"
	"errors"
	"net/netip"
	"slices"

	"k8s.io/apimachinery/pkg/util/validation"
)

type Member struct {
	Network   string `json:"network"`
	Address   string `json:"address"`
	PublicKey string `json:"publicKey"`
	Key       string `json:"key,omitempty"`
	Endpoint  string `json:"endpoint,omitempty"`
	Relay     bool   `json:"relay,omitempty"`
}

type Status struct {
	Revision string   `json:"revision"`
	Topology Topology `json:"topology"`
}

type Topology struct {
	Address string `json:"address"`
	Peers   []Peer `json:"peers"`
}

type Peer struct {
	PublicKey  string   `json:"publicKey"`
	Endpoint   string   `json:"endpoint,omitempty"`
	AllowedIPs []string `json:"allowedIPs"`
}

// Require a canonical public key that the standard WireGuard curve accepts.
// The fixed probe only checks public input. No member key is opened here.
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

// Each pair is direct if either end can be called. For two outbound-only
// peers both ends must pick the same explicitly enabled relay.
func plan(subnet string, members map[string]Member) (map[string]Topology, error) {
	pool, err := netip.ParsePrefix(subnet)
	if err != nil || !privateSubnet(pool) || pool.String() != subnet {
		return nil, errors.New("expected a canonical private IPv4 subnet with usable hosts")
	}
	byIP := map[netip.Addr]string{}
	var ips []netip.Addr
	var relay netip.Addr
	keys, endpoints := map[string]bool{}, map[string]bool{}
	for name, m := range members {
		ip, err := netip.ParseAddr(m.Address)
		if err != nil || !pool.Contains(ip) || ip == pool.Addr() || !pool.Contains(ip.Next()) || byIP[ip] != "" {
			return nil, errors.New("invalid or duplicate member address")
		}
		if !validKey(m.PublicKey) || keys[m.PublicKey] {
			return nil, errors.New("invalid or duplicate WireGuard public key")
		}
		if m.Key != "" && len(validation.IsDNS1123Subdomain(m.Key)) != 0 {
			return nil, errors.New("invalid private key reference")
		}
		if m.Endpoint != "" {
			ep, err := netip.ParseAddrPort(m.Endpoint)
			if err != nil || !ep.Addr().Is4() || !ep.Addr().IsGlobalUnicast() || ep.Port() == 0 ||
				ep.String() != m.Endpoint || pool.Contains(ep.Addr()) || endpoints[m.Endpoint] {
				return nil, errors.New("invalid or duplicate endpoint")
			}
			endpoints[m.Endpoint] = true
		}
		if m.Relay {
			if m.Endpoint == "" {
				return nil, errors.New("a relay needs an endpoint")
			}
			if !relay.IsValid() || ip.Less(relay) {
				relay = ip
			}
		}
		keys[m.PublicKey], byIP[ip] = true, name
		ips = append(ips, ip)
	}
	slices.SortFunc(ips, netip.Addr.Compare)
	views := map[string]Topology{}
	for _, local := range ips {
		routes := map[netip.Addr][]string{}
		for _, dst := range ips {
			if local == dst {
				continue
			}
			next := dst
			if members[byIP[local]].Endpoint == "" && members[byIP[dst]].Endpoint == "" {
				if !relay.IsValid() {
					return nil, errors.New("two outbound-only members need a reachable relay")
				}
				next = relay
			}
			routes[next] = append(routes[next], dst.String()+"/32")
		}
		t := Topology{Address: local.String() + "/32", Peers: []Peer{}}
		for _, next := range ips {
			if allowed := routes[next]; len(allowed) > 0 {
				m := members[byIP[next]]
				t.Peers = append(t.Peers, Peer{PublicKey: m.PublicKey, Endpoint: m.Endpoint, AllowedIPs: allowed})
			}
		}
		views[byIP[local]] = t
	}
	return views, nil
}
