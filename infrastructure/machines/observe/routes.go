package observe

import (
	"context"
	"fmt"
	"net/netip"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/machines/internal/clients"
)

const routeKind = "RouteStatuses.net.talos.dev"

// RouteStatus is kernel evidence. WireGuard's allowed IPs alone cannot tell
// us which link the kernel actually routes a packet to.
type routeStatus struct {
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

func kernelRoutes(ctx context.Context, r reader, ip string) (map[string]routeStatus, error) {
	raw, err := r.talos(ctx, ip, "get", routeKind, "--output", "json")
	if err != nil {
		return nil, err
	}
	routes, ok := clients.Resources[routeStatus](raw, ip, "network", routeKind)
	if !ok || len(routes) == 0 {
		return nil, errShape
	}
	return routes, nil
}

func (r routeStatus) involvesTunnel(pool netip.Prefix, index uint32) bool {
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
func (r routeStatus) kernelLocal(id, own string) bool {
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

// Talos v1.14.8 installs each rendered IPv4 destination with link scope
// and DefaultRouteMetric (1024). Its main-table IPv4 RouteID omits the
// outgoing interface, so also check both the link name and kernel index.
func routesMatch(t *intent.Tunnel, name string, index uint32, routes map[string]routeStatus) bool {
	pool, err := netip.ParsePrefix(t.Subnet)
	if err != nil || index == 0 {
		return false
	}
	own := t.Peers[name].Address
	want := make(map[string]bool, len(t.Peers))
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
		if !want[dst] || r.Table != "main" || r.Type != "unicast" || r.Scope != "link" || r.Protocol != "static" ||
			r.Src.String() != own || r.Flags != "" || r.Priority != 1024 || id != "inet4//"+dst+"/1024" {
			return false
		}
		delete(want, dst)
	}
	return len(want) == 0
}
