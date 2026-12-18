package networking

import (
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"strings"

	"github.com/theking90000/chomage/configuration/intent"
)

// These are the public portions of Talos LinkStatus and AddressStatus.
// A LinkSpec can contain private material and must never be queried here.
type LinkStatus struct {
	HardwareAddr, OperationalState string
	Kind, Type, Flags              string
	Index, MTU                     uint32
	LinkState                      *bool
	Wireguard                      *WireguardStatus
}

type WireguardStatus struct {
	PublicKey    string
	ListenPort   uint16
	FirewallMark *uint32
	Peers        []PeerStatus
	PrivateKey   json.RawMessage
}

type PeerStatus struct {
	PublicKey, Endpoint, PersistentKeepaliveInterval string
	PresharedKey                                     json.RawMessage
	PresharedKeyConfigured                           bool
	AllowedIPs                                       []string
}

type AddressStatus struct {
	Address              netip.Prefix
	Local                netip.Addr
	LinkName             string
	Family, Scope, Flags string
	LinkIndex            uint32
}

var (
	ErrLinkPending  = errors.New("waiting for the WireGuard interface and address")
	ErrLinkMismatch = errors.New("WireGuard interface differs from the enrolled identity")
)

// CheckLink verifies a public network snapshot. On virtual links Talos
// accepts up or unknown. ethtool can report carrier=false while the kernel
// confirms the link is running. Positive flags and the exact /32 matter.
func CheckLink(peer intent.TunnelPeer, port uint16, links map[string]LinkStatus, addresses map[string]AddressStatus) error {
	link, ok := links[tunnelLink]
	if !ok {
		return ErrLinkPending
	}
	if link.Index == 0 || link.Kind != "wireguard" || link.Type != "nohdr" || link.MTU != defaultMTU ||
		link.LinkState == nil || link.OperationalState != "up" && link.OperationalState != "unknown" ||
		link.Flags != "UP,POINTTOPOINT,RUNNING,NOARP,LOWER_UP" {
		return ErrLinkMismatch
	}
	wg := link.Wireguard
	if wg == nil || !intent.TunnelKey(peer.PublicKey) || wg.PublicKey != peer.PublicKey || port == 0 || wg.ListenPort != port ||
		wg.FirewallMark == nil || *wg.FirewallMark != 0 || wg.PrivateKey != nil || wg.Peers == nil {
		return ErrLinkMismatch
	}
	for name, other := range links {
		if name != tunnelLink && (other.Index == link.Index || other.Wireguard != nil && other.Wireguard.PublicKey == wg.PublicKey) {
			return ErrLinkMismatch
		}
	}
	ip, err := netip.ParseAddr(peer.Address)
	if err != nil || !ip.Is4() || !ip.IsPrivate() {
		return ErrLinkMismatch
	}
	want := netip.PrefixFrom(ip, 32)
	found := false
	for id, a := range addresses {
		if a.LinkName != tunnelLink && a.LinkIndex != link.Index && !strings.HasPrefix(id, tunnelLink+"/") &&
			a.Address.Addr().Unmap() != ip && a.Local.Unmap() != ip {
			continue
		}
		// Talos v1.14.8 may omit local even for an assigned IPv4 /32.
		// Always require the exact status ID, address and link, and reject
		// any conflicting local value when the server does supply it.
		if id != tunnelLink+"/"+want.String() || a.Address != want || a.Local.IsValid() && a.Local != ip || a.LinkName != tunnelLink ||
			a.LinkIndex != link.Index || a.Family != "inet4" || a.Scope != "global" || a.Flags != "permanent" {
			return ErrLinkMismatch
		}
		found = true
	}
	if !found {
		return ErrLinkPending
	}
	return nil
}

// CheckPeers compares exact peer keys and allowed IP sets. A spoke has one
// configured destination. The hub learns the authenticated transport address
// of each NATed spoke at runtime. LinkStatus alone cannot attest to a handshake.
func CheckPeers(t *intent.Tunnel, name string, status []PeerStatus) error {
	if t == nil || status == nil || t.Peers[name].PublicKey == "" || t.Peers[t.Hub].PublicKey == "" {
		return ErrLinkMismatch
	}
	want := map[string][]string{}
	sources := map[string]string{}
	for id, peer := range t.Peers {
		if id == name {
			continue
		}
		key := peer.PublicKey
		if name != t.Hub {
			key = t.Peers[t.Hub].PublicKey
		}
		if name == t.Hub {
			sources[key] = peer.Source
		}
		want[key] = append(want[key], peer.Address+"/32")
	}
	if len(status) != len(want) {
		return ErrLinkMismatch
	}
	for _, got := range status {
		allow, ok := want[got.PublicKey]
		if !ok || got.PresharedKey != nil || got.PresharedKeyConfigured {
			return ErrLinkMismatch
		}
		slices.Sort(allow)
		actual := slices.Clone(got.AllowedIPs)
		slices.Sort(actual)
		if !slices.Equal(actual, allow) {
			return ErrLinkMismatch
		}
		if name == t.Hub {
			if got.PersistentKeepaliveInterval != "0s" {
				return ErrLinkMismatch
			}
			if got.Endpoint != "" {
				endpoint, e := netip.ParseAddrPort(got.Endpoint)
				if e != nil || endpoint.Port() == 0 || endpoint.String() != got.Endpoint || endpoint.Addr().String() != sources[got.PublicKey] || !intent.TransportSource(sources[got.PublicKey]) {
					return ErrLinkMismatch
				}
			}
		} else if got.Endpoint != t.Endpoint || got.PersistentKeepaliveInterval != "25s" {
			return ErrLinkMismatch
		}
		delete(want, got.PublicKey)
	}
	return nil
}
