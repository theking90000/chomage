package talosconfig

import (
	"crypto/sha256"
	"encoding/base64"
	"maps"
	"net/netip"
	"reflect"
	"slices"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/infrastructure/networking"
)

// A peerless hub uses the future overlay settings without opening either
// UDP port. The first peer must not require replacing the cluster CNI.
const (
	hubMTU         = 1420
	hubOverlayPort = 4789
)

func only(o object, fields ...string) bool {
	for key := range o {
		if !slices.Contains(fields, key) {
			return false
		}
	}
	return true
}
func members(o object, field string) []object {
	var items []object
	for _, v := range list(o, field) {
		child, ok := v.(object)
		if !ok {
			return nil
		}
		items = append(items, child)
	}
	return items
}
func samePaths(a, b []string) bool {
	x, y := slices.Clone(a), slices.Clone(b)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(x, y)
}

// Mesh.Render emits at most one address per family and an optional
// off-prefix gateway host route immediately before each default route.
func uplink(link object, dhcp4 bool) bool {
	addresses, routes := members(link, "addresses"), members(link, "routes")
	if len(addresses) == 0 {
		return dhcp4 && len(link) == 4
	}
	configured := map[bool]bool{true: dhcp4}
	for _, entry := range addresses {
		p, err := netip.ParsePrefix(text(entry, "address"))
		if err != nil || len(entry) != 1 || p.Bits() == 0 || !hostAddress(p.Addr()) || p.Overlaps(pods) ||
			p.Overlaps(services) || configured[p.Addr().Is4()] || len(routes) == 0 {
			return false
		}
		configured[p.Addr().Is4()] = true
		destination := text(routes[0], "destination")
		if destination != "" {
			if len(routes[0]) != 1 || len(routes) < 2 {
				return false
			}
			routes = routes[1:]
		}
		gw, err := netip.ParseAddr(text(routes[0], "gateway"))
		if err != nil || len(routes[0]) != 1 || gw.Is4() != p.Addr().Is4() || gw == p.Addr() ||
			gw.Zone() != "" || !hostAddress(gw) && !gw.IsLinkLocalUnicast() {
			return false
		}
		if p.Contains(gw) != (destination == "") || destination != "" && destination != netip.PrefixFrom(gw, gw.BitLen()).String() {
			return false
		}
		routes = routes[1:]
	}
	return configured[true] && len(routes) == 0
}

func tunnel(r Request, w object) ([]string, bool) {
	if text(w, "name") != "wg0" || w["up"] != true || number(w, "mtu") < 1280 || number(w, "mtu") > 1420 ||
		!networkplan.TunnelUDPPort(number(w, "listenPort")) ||
		!only(w, "apiVersion", "kind", "name", "up", "mtu", "addresses", "routes", "privateKey", "listenPort", "peers") {
		return nil, false
	}
	key, err := base64.StdEncoding.Strict().DecodeString(text(w, "privateKey"))
	defer clear(key)
	if err != nil || base64.StdEncoding.EncodeToString(key) != text(w, "privateKey") {
		return nil, false
	}
	public, err := networking.PublicKey(key)
	if err != nil {
		return nil, false
	}
	addresses := members(w, "addresses")
	own := r.MeshIP.String() + "/32"
	if len(addresses) != 1 || len(addresses[0]) != 1 || text(addresses[0], "address") != own {
		return nil, false
	}
	// The generated patch is bound to the exact enrolled keys, routes and
	// endpoints. Only machine addresses may enter cluster firewall rules.
	if r.meshHash != ([32]byte{}) {
		return r.nodeIPs, sha256.Sum256(r.NetworkPatch) == r.meshHash && len(r.nodeIPs) == r.NodeCount-1
	}
	if r.operatorKey != "" {
		// Remove only the exact operator pair from the node view. The
		// original documents must remain intact for the native comparison.
		if public == r.operatorKey {
			return nil, false
		}
		w = maps.Clone(w)
		for _, k := range []string{"peers", "routes"} {
			w[k] = slices.Clone(list(w, k))
		}
		admin := r.AdminIPv4.String()
		if !subtractOne(w, "peers", object{"publicKey": r.operatorKey, "allowedIPs": []any{admin}}) ||
			!subtractOne(w, "routes", object{"destination": admin, "source": r.MeshIP.String()}) {
			return nil, false
		}
	}
	if r.NodeCount == 1 {
		// Mesh.Render omits both empty lists. A malformed list must never
		// collapse to an apparently empty peer or route set.
		_, peers := w["peers"]
		_, routes := w["routes"]
		return nil, !peers && !routes && number(w, "mtu") == hubMTU && number(w, "listenPort") != hubOverlayPort
	}
	var ips, allowed []string
	for _, route := range members(w, "routes") {
		p, err := netip.ParsePrefix(text(route, "destination"))
		if err != nil || !p.Addr().Is4() || !p.Addr().IsPrivate() || !hostAddress(p.Addr()) || p.Bits() != 32 || p.String() == own || slices.Contains(ips, p.String()) ||
			text(route, "source") != r.MeshIP.String() || !only(route, "destination", "source") {
			return nil, false
		}
		ips = append(ips, p.String())
	}
	if slices.Contains(ips, r.AdminIPv4.String()) || len(ips) != r.NodeCount-1 || r.Endpoint != r.MeshIP && !slices.Contains(ips, r.Endpoint.String()+"/32") {
		return nil, false
	}
	for _, san := range r.AdditionalSANs {
		if slices.Contains(ips, san.String()+"/32") {
			return nil, false
		}
	}
	peers := members(w, "peers")
	if r.Role == "worker" && (len(peers) != 1 || text(peers[0], "endpoint") == "") {
		return nil, false
	}
	seen := map[string]bool{public: true, r.operatorKey: true}
	for _, peer := range peers {
		k := text(peer, "publicKey")
		if !random32(k) || seen[k] || !only(peer, "publicKey", "allowedIPs", "endpoint", "persistentKeepaliveInterval") {
			return nil, false
		}
		seen[k] = true
		ranges := list(peer, "allowedIPs")
		if endpoint := text(peer, "endpoint"); endpoint != "" {
			ep, err := netip.ParseAddrPort(endpoint)
			if err != nil || len(peers) != 1 || !ep.Addr().IsGlobalUnicast() || ep.Addr().IsPrivate() || int(ep.Port()) != number(w, "listenPort") ||
				slices.Contains(r.AdditionalSANs, ep.Addr()) ||
				text(peer, "persistentKeepaliveInterval") != "25s" {
				return nil, false
			}
		} else if len(ranges) != 1 || len(peers) != len(ips) || peer["persistentKeepaliveInterval"] != nil {
			return nil, false
		}
		for _, v := range ranges {
			ip, _ := v.(string)
			allowed = append(allowed, ip)
		}
	}
	return ips, samePaths(ips, allowed)
}

// Validate the narrow patch surface before giving it to the native merger.
// Only the networking package owns the topology and public key inventory.
// A network patch never gets to mutate installation, PKI or Kubernetes docs.
func mesh(r Request, docs []object) (int, int, bool) {
	if !r.MeshIP.IsValid() || !r.validTarget() {
		return 0, 0, false
	}
	var alias, link, dhcp, wg object
	rules := map[string]object{}
	block, resolver := false, false
	for _, doc := range docs {
		if text(doc, "apiVersion") != "v1alpha1" {
			return 0, 0, false
		}
		switch text(doc, "kind") {
		case "LinkAliasConfig":
			if alias != nil || !coreapi.MAC(r.uplinkMAC) || !reflect.DeepEqual(doc, uplinkAlias(r.uplinkMAC)) {
				return 0, 0, false
			}
			alias = doc
		case "LinkConfig":
			if link != nil || !validLink(text(doc, "name")) || doc["up"] != true || !only(doc, "apiVersion", "kind", "name", "up", "addresses", "routes") {
				return 0, 0, false
			}
			link = doc
		case "DHCPv4Config":
			if dhcp != nil || text(doc, "clientIdentifier") != "mac" || !only(doc, "apiVersion", "kind", "name", "clientIdentifier") {
				return 0, 0, false
			}
			dhcp = doc
		case "ResolverConfig":
			resolvers := members(doc, "nameservers")
			if resolver || len(resolvers) == 0 || len(resolvers) > 8 || !only(doc, "apiVersion", "kind", "nameservers") {
				return 0, 0, false
			}
			for _, entry := range resolvers {
				ip, err := netip.ParseAddr(text(entry, "address"))
				if err != nil || len(entry) != 1 || !hostAddress(ip) {
					return 0, 0, false
				}
			}
			resolver = true
		case "WireguardConfig":
			if wg != nil {
				return 0, 0, false
			}
			wg = doc
		case "NetworkDefaultActionConfig":
			if block || text(doc, "ingress") != "block" || !only(doc, "apiVersion", "kind", "ingress") {
				return 0, 0, false
			}
			block = true
		case "NetworkRuleConfig":
			name := text(doc, "name")
			if rules[name] != nil || !only(doc, "apiVersion", "kind", "name", "portSelector", "ingress") {
				return 0, 0, false
			}
			rules[name] = doc
		default:
			return 0, 0, false
		}
	}
	if r.uplinkMAC != "" && (alias == nil || text(link, "name") != networking.UplinkAlias) {
		return 0, 0, false
	}
	if !block || link == nil || wg == nil || dhcp != nil && text(dhcp, "name") != text(link, "name") || !uplink(link, dhcp != nil) {
		return 0, 0, false
	}
	if r.NodeCount == 1 && dhcp == nil && len(r.AdditionalSANs) == 1 {
		for _, address := range members(link, "addresses") {
			// uplink already checked the address syntax and family count.
			p, _ := netip.ParsePrefix(text(address, "address"))
			if p.Addr().Is4() && p.Addr() != r.AdditionalSANs[0] {
				return 0, 0, false
			}
		}
	}
	ips, ok := tunnel(r, wg)
	if !ok {
		return 0, 0, false
	}
	port := number(wg, "listenPort")
	overlay := 0
	control := r.Role == "controlplane"
	peerless := r.NodeCount == 1
	admin := r.AdminIPv4.String()
	portable := r.operatorKey != ""
	bound := r.meshHash != ([32]byte{})
	expected := 2
	wireguard := r.wireIngress
	if portable && wireguard == nil {
		wireguard = kind("NetworkRuleConfig", object{
			"name":         "chomage-wireguard",
			"portSelector": object{"protocol": "udp", "ports": []any{port}},
			"ingress":      []any{object{"subnet": "0.0.0.0/0"}},
		})
	}
	if wireguard != nil {
		expected++
		if !reflect.DeepEqual(rules["chomage-wireguard"], wireguard) || portable && !bound && (rules["chomage-etcd"] != nil || rules["chomage-kubelet"] != nil) {
			return 0, 0, false
		}
	}
	if peerless && (len(rules) != expected || rules["chomage-apid"] == nil || rules["chomage-kube-api"] == nil) {
		return 0, 0, false
	}
	for name, rule := range rules {
		if wireguard != nil && name == "chomage-wireguard" {
			continue
		}
		ports := list(rule, "portSelector", "ports")
		selector, _ := rule["portSelector"].(object)
		policy := members(rule, "ingress")
		if len(selector) != 2 || len(ports) == 0 || len(policy) == 0 {
			return 0, 0, false
		}
		var sources []string
		for _, entry := range policy {
			p, err := netip.ParsePrefix(text(entry, "subnet"))
			if err != nil || len(entry) != 1 || p != p.Masked() || p.Bits() == 0 || !p.Addr().IsGlobalUnicast() || p.Addr().Is4In6() ||
				p.Overlaps(services) || p.Overlaps(pods) && (p != pods || name != "chomage-kube-api") {
				return 0, 0, false
			}
			known := slices.Contains(ips, p.String())
			private := p.Addr().IsPrivate() && p.Bits() >= privateBits(p.Addr())
			switch name {
			case "chomage-wireguard":
			case "chomage-apid":
				if !control && !known || !private && !p.IsSingleIP() || r.AdminIPv4.IsValid() && !known && p != r.AdminIPv4 {
					return 0, 0, false
				}
			case "chomage-kube-api":
				if !control || !private && p != r.AdminIPv4 {
					return 0, 0, false
				}
			default:
				if !known {
					return 0, 0, false
				}
			}
			sources = append(sources, p.String())
		}
		protocol := text(rule, "portSelector", "protocol")
		switch name {
		case "chomage-wireguard":
			ok = protocol == "udp" && len(ports) == 1 && ports[0] == port
		case "chomage-overlay":
			overlay, _ = ports[0].(int)
			ok = protocol == "udp" && len(ports) == 1 && networkplan.TunnelUDPPort(overlay) && overlay != port && samePaths(sources, ips)
		case "chomage-etcd":
			ok = control && protocol == "tcp" && len(ports) == 2 && ports[0] == 2379 && ports[1] == 2380
		case "chomage-trustd":
			ok = control && protocol == "tcp" && len(ports) == 1 && ports[0] == 50001 && samePaths(sources, ips)
		case "chomage-kubelet":
			ok = protocol == "tcp" && len(ports) == 1 && ports[0] == 10250
		case "chomage-apid":
			ok = protocol == "tcp" && len(ports) == 1 && ports[0] == 50000
			if bound {
				want := slices.Clone(r.controlIPs)
				if portable {
					want = append(want, admin)
				}
				ok = ok && samePaths(sources, want)
			} else if r.AdminIPv4.IsValid() {
				ok = ok && slices.Contains(sources, admin) && (!(peerless || portable) || len(sources) == 1)
			}
		case "chomage-kube-api":
			ok = control && protocol == "tcp" && len(ports) == 1 && ports[0] == 6443 && slices.Contains(sources, podSubnet)
			if r.AdminIPv4.IsValid() {
				ok = ok && samePaths(sources, append(slices.Clone(ips), podSubnet, admin))
			}
			for _, ip := range ips {
				ok = ok && slices.Contains(sources, ip)
			}
		default:
			return 0, 0, false
		}
		if bound && (name == "chomage-etcd" || name == "chomage-kubelet") {
			ok = ok && samePaths(sources, r.controlIPs)
		}
		if !ok {
			return 0, 0, false
		}
	}
	if bound && len(r.controlIPs) != 0 && (rules["chomage-kubelet"] == nil || control && rules["chomage-etcd"] == nil) {
		return 0, 0, false
	}
	if peerless {
		return hubMTU, hubOverlayPort, true
	}
	ok = overlay != 0 && rules["chomage-wireguard"] != nil && rules["chomage-apid"] != nil
	if control {
		ok = ok && rules["chomage-kube-api"] != nil && rules["chomage-trustd"] != nil
	} else {
		ok = ok && rules["chomage-kubelet"] != nil
	}
	return number(wg, "mtu"), overlay, ok
}

func privateBits(a netip.Addr) int {
	if a.Is6() {
		return 7
	}
	switch a.As4()[0] {
	case 10:
		return 8
	case 172:
		return 12
	default:
		return 16
	}
}
