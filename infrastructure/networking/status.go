package networking

import (
	"encoding/json"
	"errors"
	"fmt"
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
func CheckLink(t *intent.Tunnel, name string, port uint16, links map[string]LinkStatus, addresses map[string]AddressStatus) error {
	if t == nil || t.Peers[name].PublicKey == "" {
		return ErrLinkMismatch
	}
	peer := t.Peers[name]
	if t.Operator != nil && operatorAlias(*t.Operator, links, addresses) {
		return ErrLinkMismatch
	}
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

// The operator identity belongs to a remote client. No machine can own its
// address or key, or grant it access through a second WireGuard interface.
func operatorAlias(op intent.TunnelPeer, links map[string]LinkStatus, addresses map[string]AddressStatus) bool {
	ip, err := netip.ParseAddr(op.Address)
	if err != nil || !ip.Is4() {
		return true
	}
	for _, a := range addresses {
		if a.Address.Addr().Unmap() == ip || a.Local.Unmap() == ip {
			return true
		}
	}
	for name, link := range links {
		wg := link.Wireguard
		if wg == nil {
			continue
		}
		if wg.PublicKey == op.PublicKey {
			return true
		}
		if name == tunnelLink {
			continue // CheckPeers verifies the exact wg0 membership.
		}
		for _, peer := range wg.Peers {
			if peer.PublicKey == op.PublicKey {
				return true
			}
			for _, allowed := range peer.AllowedIPs {
				p, err := netip.ParsePrefix(allowed)
				if err != nil || p.Contains(ip) {
					return true
				}
			}
		}
	}
	return false
}

// ExternalMetric distinguishes dedicated external /32 routes from node
// and recovery routes. Unrecognized routes must block reconciliation.
const ExternalMetric = 2048

// ObservedHub resolves the existing external peers from public evidence.
// CheckPeers and RoutesMatch still have to verify the whole snapshot.
func ObservedHub(c intent.Config, peers []PeerStatus, routes map[string]RouteStatus) (*intent.Tunnel, error) {
	t := *c.Tunnel
	t.External = map[string]string{}
	for _, p := range peers {
		if len(p.AllowedIPs) != 1 {
			continue
		}
		dst := p.AllowedIPs[0]
		if _, ok := routes[fmt.Sprintf("inet4//%s/%d", dst, ExternalMetric)]; !ok {
			continue
		}
		prefix, err := netip.ParsePrefix(dst)
		if err != nil || prefix.Bits() != 32 {
			return nil, ErrLinkMismatch
		}
		t.External[prefix.Addr().String()] = p.PublicKey
	}
	c.Tunnel = &t
	if len(t.External) > 0 && c.ValidateAccess() != nil {
		return nil, ErrLinkMismatch
	}
	return &t, nil
}

// CheckPeers compares exact peer keys and allowed IP sets. A spoke has one
// configured destination. The hub learns the authenticated transport address
// of each NATed spoke at runtime. Honor explicit source pins while allowing
// authenticated roaming on public UDP listeners. LinkStatus alone cannot attest to a handshake.
func CheckPeers(t *intent.Tunnel, name string, status []PeerStatus) error {
	if t == nil || status == nil || t.Peers[name].PublicKey == "" || t.Peers[t.Hub].PublicKey == "" {
		return ErrLinkMismatch
	}
	want := map[string][]string{}
	sources := map[string]string{}
	op := t.Operator
	if op != nil {
		addr, err := t.OperatorAddress()
		if err != nil || op.Address != addr || op.Source != "" || !intent.TunnelKey(op.PublicKey) {
			return ErrLinkMismatch
		}
		if name == t.Hub {
			want[op.PublicKey] = []string{op.Address + "/32"}
			for ip, public := range t.External {
				want[public] = []string{ip + "/32"}
			}
		}
	}
	for id, peer := range t.Peers {
		if op != nil && (peer.PublicKey == op.PublicKey || peer.Address == op.Address) {
			return ErrLinkMismatch
		}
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
				if e != nil || !endpoint.Addr().Is4() || endpoint.Port() == 0 || endpoint.String() != got.Endpoint {
					return ErrLinkMismatch
				}
				source := sources[got.PublicKey]
				if (op == nil || source != "") && (endpoint.Addr().String() != source || !intent.TransportSource(source)) {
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

// RouteStatus is kernel evidence. WireGuard's allowed IPs alone cannot tell
// us which link the kernel actually routes a packet to.
type RouteStatus struct {
	Family, Table, Scope, Type, Protocol, Flags string
	Dst                                         *netip.Prefix
	Src, Gateway                                netip.Addr
	OutLinkName                                 string
	OutLinkIndex, Priority                      uint32
	NextHops                                    []struct {
		OutLinkName string
		Gateway     netip.Addr
	}
}

func (r RouteStatus) involvesTunnel(pool netip.Prefix, index uint32) bool {
	// A physical default route covers every peer by design. Other prefixes
	// overlapping the reserved pool could compete with an approved route.
	if r.Dst.Bits() > 0 && r.Dst.Overlaps(pool) || r.OutLinkName == "wg0" || r.OutLinkIndex == index || pool.Contains(r.Gateway) {
		return true
	}
	for _, hop := range r.NextHops {
		if hop.OutLinkName == "wg0" || pool.Contains(hop.Gateway) {
			return true
		}
	}
	return false
}

// Linux may expose its own address and link multicast entries. Neither
// grants a peer route. Their metrics can vary and local src may be absent.
func (r RouteStatus) kernelLocal(id, own string) bool {
	if r.Protocol != "kernel" {
		return false
	}
	switch r.Dst.String() {
	case own + "/32":
		return r.Type == "local" && r.Scope == "host" && (!r.Src.IsValid() || r.Src.String() == own) &&
			id == fmt.Sprintf("local/inet4//%s/%d", r.Dst, r.Priority)
	case "ff00::/8":
		return r.Type == "multicast" && r.Scope == "global" && !r.Src.IsValid() &&
			id == fmt.Sprintf("local/wg0/inet6//%s/%d", r.Dst, r.Priority)
	}
	return false
}

// RoutesMatch checks every expected peer route and rules out competing routes.
// Talos v1.14.8 installs each rendered IPv4 destination with link scope
// and DefaultRouteMetric (1024). Its main-table IPv4 RouteID omits the
// outgoing interface, so also check both the link name and kernel index.
func RoutesMatch(t *intent.Tunnel, name string, index uint32, routes map[string]RouteStatus) bool {
	if t == nil || t.Peers[name].Address == "" || len(routes) == 0 {
		return false
	}
	pool, err := netip.ParsePrefix(t.Subnet)
	if err != nil || index == 0 {
		return false
	}
	own := t.Peers[name].Address
	want := make(map[string]bool, len(t.Peers))
	if name == t.Hub && t.Operator != nil {
		want[t.Operator.Address+"/32"] = true
		for ip := range t.External {
			want[ip+"/32"] = true
		}
	}
	for other, peer := range t.Peers {
		if other != name {
			want[peer.Address+"/32"] = true
		}
	}
	local := map[string]bool{}
	for id, r := range routes {
		// Talos encodes a default route as an empty destination or /0.
		if r.Dst == nil || r.Family != "inet4" && r.Family != "inet6" ||
			r.Dst.IsValid() && (r.Dst.Addr().Is4() != (r.Family == "inet4") || r.Dst.Addr().Is4In6() || *r.Dst != r.Dst.Masked()) {
			return false
		}
		if t.Operator != nil && r.Src.Unmap().String() == t.Operator.Address {
			return false
		}
		if !r.involvesTunnel(pool, index) {
			continue
		}
		if r.OutLinkName != "wg0" || r.OutLinkIndex != index || r.Gateway.IsValid() || r.NextHops != nil {
			return false
		}
		dst := r.Dst.String()
		if r.Table == "local" {
			if local[dst] || !r.kernelLocal(id, own) {
				return false
			}
			local[dst] = true
			continue
		}
		metric := uint32(1024)
		if name == t.Hub && t.External[r.Dst.Addr().String()] != "" {
			metric = ExternalMetric
		}
		if !want[dst] || r.Table != "main" || r.Type != "unicast" || r.Scope != "link" || r.Protocol != "static" ||
			r.Src.String() != own || r.Flags != "" || r.Priority != metric || id != fmt.Sprintf("inet4//%s/%d", dst, metric) {
			return false
		}
		delete(want, dst)
	}
	return len(want) == 0
}
