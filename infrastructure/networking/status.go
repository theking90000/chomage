package networking

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/plan"
)

// These are the public portions of Talos LinkStatus and AddressStatus.
// A LinkSpec can contain private material and must never be queried here.
type LinkStatus struct {
	HardwareAddr, PermanentAddr, Alias string
	OperationalState                   string
	Kind, Type, Flags                  string
	Index, MTU                         uint32
	LinkState                          *bool
	Wireguard                          *WireguardStatus
}

// PhysicalUplink returns the kernel name used in AddressStatus. A renamed
// NIC must carry the MAC-selected alias. Older name-bound links still have
// to match the verified name. Reject collisions even on inactive devices.
func PhysicalUplink(links map[string]LinkStatus, mac, expected string) (string, error) {
	if !coreapi.MAC(mac) {
		return "", ErrLinkMismatch
	}
	var found string
	for name, link := range links {
		aliased := link.Alias == UplinkAlias
		active := strings.EqualFold(link.HardwareAddr, mac)
		permanent := strings.EqualFold(link.PermanentAddr, mac)
		if !active && !permanent && !aliased && name != UplinkAlias {
			continue
		}
		if found != "" || !active || link.OperationalState != "up" || name == tunnelLink || name == "lo" || name == UplinkAlias {
			return "", ErrLinkMismatch
		}
		if aliased {
			if link.Kind != "" || link.Type != "ether" || link.PermanentAddr != "" && !permanent {
				return "", ErrLinkMismatch
			}
		} else if expected != "" && name != expected {
			return "", ErrLinkMismatch
		}
		found = name
	}
	if found == "" {
		return "", ErrLinkMismatch
	}
	return found, nil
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
func CheckLink(t *networkplan.ResolvedNetwork, name string, port uint16, links map[string]LinkStatus, addresses map[string]AddressStatus) error {
	if t == nil || t.Peers[name].PublicKey == "" {
		return ErrLinkMismatch
	}
	peer := t.Peers[name]
	if t.Operator != nil && operatorAlias(*t.Operator, links, addresses) {
		return ErrLinkMismatch
	}
	device := t.LinkName()
	link, ok := links[device]
	if !ok {
		return ErrLinkPending
	}
	if link.Index == 0 || link.Kind != "wireguard" || link.Type != "nohdr" || link.MTU != defaultMTU ||
		link.LinkState == nil || link.OperationalState != "up" && link.OperationalState != "unknown" ||
		link.Flags != "UP,POINTTOPOINT,RUNNING,NOARP,LOWER_UP" {
		return ErrLinkMismatch
	}
	wg := link.Wireguard
	if wg == nil || !networkplan.TunnelKey(peer.PublicKey) || wg.PublicKey != peer.PublicKey || wg.ListenPort == 0 || (port != 0 || t.Hub != "") && wg.ListenPort != port ||
		wg.FirewallMark == nil || *wg.FirewallMark != 0 || wg.PrivateKey != nil || wg.Peers == nil && (t.Hub != "" || len(t.Members) > 1) {
		return ErrLinkMismatch
	}
	for name, other := range links {
		if name != device && (other.Index == link.Index || other.Wireguard != nil && other.Wireguard.PublicKey == wg.PublicKey) {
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
		if a.LinkName != device && a.LinkIndex != link.Index && !strings.HasPrefix(id, device+"/") &&
			a.Address.Addr().Unmap() != ip && a.Local.Unmap() != ip {
			continue
		}
		// Talos v1.14.8 may omit local even for an assigned IPv4 /32.
		// Always require the exact status ID, address and link, and reject
		// any conflicting local value when the server does supply it.
		if id != device+"/"+want.String() || a.Address != want || a.Local.IsValid() && a.Local != ip || a.LinkName != device ||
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
func operatorAlias(op networkplan.WireGuardPeer, links map[string]LinkStatus, addresses map[string]AddressStatus) bool {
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
const RoutedMetric = 3072

// Strip learned roaming endpoints. Only configured destinations have
// keepalives. Never retain client transport addresses in observations.
func publicPeers(status []PeerStatus) ([]peer, error) {
	if status == nil {
		return nil, ErrLinkMismatch
	}
	seen := map[string]bool{}
	var peers []peer
	for _, got := range status {
		if got.PresharedKey != nil || got.PresharedKeyConfigured || seen[got.PublicKey] || !networkplan.TunnelKey(got.PublicKey) || len(got.AllowedIPs) == 0 {
			return nil, ErrLinkMismatch
		}
		seen[got.PublicKey] = true
		p := peer{PublicKey: got.PublicKey, AllowedIPs: slices.Clone(got.AllowedIPs)}
		slices.Sort(p.AllowedIPs)
		ep, err := netip.ParseAddrPort(got.Endpoint)
		if got.Endpoint != "" && (err != nil || !ep.Addr().Is4() || ep.Port() == 0 || ep.String() != got.Endpoint) {
			return nil, ErrLinkMismatch
		}
		switch got.PersistentKeepaliveInterval {
		case "0s":
			// WireGuard learns the return endpoint for outbound peers.
		case "25s":
			if err != nil || !networkplan.TransportSource(ep.Addr().String()) {
				return nil, ErrLinkMismatch
			}
			p.Endpoint, p.Keepalive = got.Endpoint, "25s"
		default:
			return nil, ErrLinkMismatch
		}
		peers = append(peers, p)
	}
	return peers, nil
}

// CheckPeers compares every key, endpoint and exact set of allowed hosts.
func CheckPeers(t *networkplan.ResolvedNetwork, name string, status []PeerStatus) error {
	_, err := ActiveRelay(t, name, status)
	return err
}

// ActiveRelay accepts only a complete layout from the same planner as the
// watcher. An authorized next hop is a runtime choice, not declared drift.
func ActiveRelay(t *networkplan.ResolvedNetwork, name string, status []PeerStatus) (string, error) {
	if t == nil {
		return "", ErrLinkMismatch
	}
	for _, relay := range t.Members.Relays() {
		if CheckPeersVia(t, name, status, relay) == nil {
			return relay, nil
		}
	}
	// Direct links need no relay.
	return "", CheckPeersVia(t, name, status, "")
}

func CheckPeersVia(t *networkplan.ResolvedNetwork, name string, status []PeerStatus, relay string) error {
	if t == nil || t.Peers[name].PublicKey == "" || t.Hub != "" && t.Peers[t.Hub].PublicKey == "" {
		return ErrLinkMismatch
	}
	if op := t.Operator; op != nil {
		addr, err := t.OperatorAddress()
		if err != nil || op.Address != addr || !networkplan.TunnelKey(op.PublicKey) {
			return ErrLinkMismatch
		}
	}
	want, err := PlanVia(t, name, relay)
	if err != nil {
		return err
	}
	if t.Hub == "" && len(want.Peers) == 0 && len(status) == 0 {
		return nil
	}
	got, err := publicPeers(status)
	if err != nil || len(got) != len(want.Peers) {
		return ErrLinkMismatch
	}
	byKey := map[string]peer{}
	for _, p := range got {
		byKey[p.PublicKey] = p
	}
	for _, p := range want.Peers {
		actual := byKey[p.PublicKey]
		if actual.Endpoint != p.Endpoint || actual.Keepalive != p.Keepalive || !slices.Equal(actual.AllowedIPs, p.AllowedIPs) {
			return ErrLinkMismatch
		}
	}
	return nil
}

// ObservedWireGuard admits a change only from an identifiable managed
// layout. All node routes and the isolated recovery pair must still exist.
// External hosts are distinguished by a dedicated kernel route metric.
func ObservedWireGuard(t *networkplan.ResolvedNetwork, name string, link LinkStatus, routes map[string]RouteStatus) (*WireGuard, error) {
	op := t.Operator
	if op == nil || link.Wireguard == nil {
		return nil, ErrLinkMismatch
	}
	peers, err := publicPeers(link.Wireguard.Peers)
	pool, e := netip.ParsePrefix(t.Subnet)
	if err != nil || e != nil {
		return nil, ErrLinkMismatch
	}
	own := t.Peers[name]
	current := *t
	current.External = map[string]string{}
	out := &WireGuard{ListenPort: link.Wireguard.ListenPort, Peers: peers}
	nodes := map[string]string{}
	nodeIPs := map[string]bool{}
	direct := map[string]bool{}
	for nodeName, n := range t.Peers {
		direct[n.Address] = t.RecoveryEndpoint(nodeName)
		nodes[n.PublicKey] = n.Address
		nodeIPs[n.Address] = true
	}
	seen := map[string]bool{own.Address: true}
	for _, p := range peers {
		node := nodes[p.PublicKey]
		if node != "" && !slices.Contains(p.AllowedIPs, node+"/32") {
			return nil, ErrLinkMismatch
		}
		if p.PublicKey == op.PublicKey && (!t.RecoveryEndpoint(name) || p.Endpoint != "" || !slices.Equal(p.AllowedIPs, []string{op.Address + "/32"})) {
			return nil, ErrLinkMismatch
		}
		hasExternal := false
		for _, dst := range p.AllowedIPs {
			prefix, e := netip.ParsePrefix(dst)
			ip := prefix.Addr().String()
			if e == nil && networkplan.RoutedPrefix(prefix) && !pool.Overlaps(prefix) {
				out.Routes = append(out.Routes, route{Destination: dst, Source: own.Address, Metric: RoutedMetric})
				continue
			}
			if e != nil || prefix.Bits() != 32 || !pool.Contains(prefix.Addr()) || prefix.Addr() == pool.Addr() || !pool.Contains(prefix.Addr().Next()) || seen[ip] {
				return nil, ErrLinkMismatch
			}
			seen[ip] = true
			r := route{Source: own.Address, Destination: dst}
			if _, ok := routes[fmt.Sprintf("inet4//%s/%d", dst, ExternalMetric)]; ok {
				current.External[ip] = p.PublicKey
				hasExternal = true
				r.Metric = ExternalMetric
			} else if ip == op.Address {
				if p.PublicKey != op.PublicKey {
					return nil, ErrLinkMismatch
				}
			} else if node != ip && (!nodeIPs[ip] || t.RecoveryEndpoint(name) || direct[ip] || p.Endpoint == "") {
				return nil, ErrLinkMismatch
			}
			out.Routes = append(out.Routes, r)
		}
		if node == "" && p.PublicKey != op.PublicKey && !hasExternal {
			return nil, ErrLinkMismatch
		}
	}
	for _, ip := range nodes {
		if !seen[ip] || current.External[ip] != "" {
			return nil, ErrLinkMismatch
		}
	}
	if seen[op.Address] != t.RecoveryEndpoint(name) || current.External[op.Address] != "" || !matchRoutes(&current, name, link.Index, routes, out.Routes) {
		return nil, ErrLinkMismatch
	}
	return out, nil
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

// DefaultUplink identifies an unpinned NIC from the main IPv4 routing table.
// Both the kernel index and the name must refer to the same physical link.
func DefaultUplink(links map[string]LinkStatus, routes map[string]RouteStatus) (string, error) {
	var name string
	for _, route := range routes {
		if route.Family != "inet4" || route.Table != "main" {
			continue
		}
		if route.Dst == nil {
			return "", errors.New("incomplete IPv4 route during uplink discovery")
		}
		if route.Dst.IsValid() && route.Dst.Bits() != 0 {
			continue
		}
		if name != "" || route.Type != "unicast" || len(route.NextHops) != 0 {
			return "", errors.New("ambiguous IPv4 default route, verify the physical uplink")
		}
		name = route.OutLinkName
		link := links[name]
		if name == "" || route.OutLinkIndex == 0 || route.OutLinkIndex != link.Index || link.Kind != "" || link.Type != "ether" ||
			link.PermanentAddr != "" && !strings.EqualFold(link.PermanentAddr, link.HardwareAddr) {
			return "", errors.New("IPv4 default route does not identify a physical Ethernet interface")
		}
	}
	if name == "" {
		return "", errors.New("no main IPv4 default route to identify the physical uplink")
	}
	mac := strings.ToLower(links[name].HardwareAddr)
	if link, err := PhysicalUplink(links, mac, name); err != nil || link != name {
		return "", errors.New("cannot verify the default route's physical interface and MAC")
	}
	return name, nil
}

func (r RouteStatus) involvesTunnel(pool netip.Prefix, index uint32, device string) bool {
	// A physical default route covers every peer by design. Other prefixes
	// overlapping the reserved pool could compete with an approved route.
	if r.Dst.Bits() > 0 && r.Dst.Overlaps(pool) || r.OutLinkName == device || r.OutLinkIndex == index || pool.Contains(r.Gateway) {
		return true
	}
	for _, hop := range r.NextHops {
		if hop.OutLinkName == device || pool.Contains(hop.Gateway) {
			return true
		}
	}
	return false
}

// Linux may expose its own address and link multicast entries. Neither
// grants a peer route. Their metrics can vary and local src may be absent.
func (r RouteStatus) kernelLocal(id, own, device string) bool {
	if r.Protocol != "kernel" {
		return false
	}
	switch r.Dst.String() {
	case own + "/32":
		return r.Type == "local" && r.Scope == "host" && (!r.Src.IsValid() || r.Src.String() == own) &&
			id == fmt.Sprintf("local/inet4//%s/%d", r.Dst, r.Priority)
	case "ff00::/8":
		return r.Type == "multicast" && r.Scope == "global" && !r.Src.IsValid() &&
			id == fmt.Sprintf("local/%s/inet6//%s/%d", device, r.Dst, r.Priority)
	}
	return false
}

// RoutesMatch checks every expected peer route and rules out competing routes.
// Talos v1.14.8 installs each rendered IPv4 destination with link scope
// and DefaultRouteMetric (1024). Its main-table IPv4 RouteID omits the
// outgoing interface, so also check both the link name and kernel index.
func RoutesMatch(t *networkplan.ResolvedNetwork, name string, index uint32, routes map[string]RouteStatus) bool {
	if t == nil || t.Peers[name].Address == "" || len(routes) == 0 {
		return false
	}
	plan, err := Plan(t, name)
	return err == nil && matchRoutes(t, name, index, routes, plan.Routes)
}

func matchRoutes(t *networkplan.ResolvedNetwork, name string, index uint32, routes map[string]RouteStatus, expected []route) bool {
	device := t.LinkName()
	pool, err := netip.ParsePrefix(t.Subnet)
	if err != nil || index == 0 {
		return false
	}
	own := t.Peers[name].Address
	want := map[string]uint32{}
	for _, r := range expected {
		metric := uint32(r.Metric)
		if metric == 0 {
			metric = 1024
		}
		if want[r.Destination] != 0 {
			return false
		}
		want[r.Destination] = metric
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
		if !r.involvesTunnel(pool, index, device) {
			continue
		}
		if r.OutLinkName != device || r.OutLinkIndex != index || r.Gateway.IsValid() || r.NextHops != nil {
			return false
		}
		dst := r.Dst.String()
		if r.Table == "local" {
			if local[dst] || !r.kernelLocal(id, own, device) {
				return false
			}
			local[dst] = true
			continue
		}
		metric := want[dst]
		if metric == 0 || r.Table != "main" || r.Type != "unicast" || r.Scope != "link" || r.Protocol != "static" ||
			r.Src.String() != own || r.Flags != "" || r.Priority != metric || id != fmt.Sprintf("inet4//%s/%d", dst, metric) {
			return false
		}
		delete(want, dst)
	}
	return len(want) == 0
}
