package networking

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strings"

	"github.com/siderolabs/talos/pkg/machinery/constants"
	"github.com/theking90000/chomage/configuration/intent"

	"go.yaml.in/yaml/v3"
)

type address struct {
	Address string `yaml:"address"`
}
type route struct {
	Metric      int    `yaml:"metric,omitempty"`
	Destination string `yaml:"destination,omitempty"`
	Gateway     string `yaml:"gateway,omitempty"`
	Source      string `yaml:"source,omitempty"`
}
type peer struct {
	PublicKey  string   `yaml:"publicKey"`
	Endpoint   string   `yaml:"endpoint,omitempty"`
	Keepalive  string   `yaml:"persistentKeepaliveInterval,omitempty"`
	AllowedIPs []string `yaml:"allowedIPs"`
}
type subnet struct {
	Subnet string `yaml:"subnet"`
}
type ports struct {
	Protocol string   `yaml:"protocol"`
	Ports    []uint16 `yaml:"ports"`
}
type document struct {
	APIVersion   string            `yaml:"apiVersion"`
	Kind         string            `yaml:"kind"`
	Name         string            `yaml:"name,omitempty"`
	Up           bool              `yaml:"up,omitempty"`
	MTU          uint16            `yaml:"mtu,omitempty"`
	Addresses    []address         `yaml:"addresses,omitempty"`
	Routes       []route           `yaml:"routes,omitempty"`
	ClientID     string            `yaml:"clientIdentifier,omitempty"`
	Nameservers  []address         `yaml:"nameservers,omitempty"`
	PrivateKey   string            `yaml:"privateKey,omitempty"`
	ListenPort   uint16            `yaml:"listenPort,omitempty"`
	Peers        []peer            `yaml:"peers,omitempty"`
	LinkSelector map[string]string `yaml:"selector,omitempty"`
	Selector     *ports            `yaml:"portSelector,omitempty"`
	Ingress      any               `yaml:"ingress,omitempty"`
}

func host(a netip.Addr) netip.Prefix { return netip.PrefixFrom(a, a.BitLen()) }

// UplinkAlias is local to one machine. Talos resolves it to the physical
// link before creating address, route and DHCP resources.
const UplinkAlias = "uplink0"

// UplinkSelector uses the hardware address only on drivers that report no
// permanent address. Never accept a different permanent address.
func UplinkSelector(mac string) string {
	return fmt.Sprintf(`mac(size(link.permanent_addr) == 0 ? link.hardware_addr : link.permanent_addr) == %q`, mac)
}

func (n Node) uplink() []document {
	name := n.Link
	var docs []document
	if n.MAC != "" {
		name = UplinkAlias
		docs = append(docs, document{Kind: "LinkAliasConfig", Name: name,
			LinkSelector: map[string]string{"match": UplinkSelector(n.MAC)}})
	}
	link := document{Kind: "LinkConfig", Name: name, Up: true}
	for _, v := range []struct {
		local   netip.Prefix
		gateway netip.Addr
	}{{n.IPv4, n.Gateway4}, {n.IPv6, n.Gateway6}} {
		if !v.local.IsValid() {
			continue
		}
		link.Addresses = append(link.Addresses, address{v.local.String()})
		if !v.local.Contains(v.gateway) {
			// A route without a gateway is link-scoped. Install direct
			// reachability to an off-prefix gateway before the default.
			link.Routes = append(link.Routes, route{Destination: host(v.gateway).String()})
		}
		// In v1.14.8 the gateway alone selects the default route's
		// family. Explicit zero-prefix destinations fail validation.
		link.Routes = append(link.Routes, route{Gateway: v.gateway.String()})
	}
	docs = append(docs, link)
	if n.DHCP4 {
		docs = append(docs, document{Kind: "DHCPv4Config", Name: name, ClientID: "mac"})
	}
	if len(n.Resolvers) > 0 {
		resolver := document{Kind: "ResolverConfig"}
		for _, ip := range n.Resolvers {
			resolver.Nameservers = append(resolver.Nameservers, address{ip.String()})
		}
		docs = append(docs, resolver)
	}
	return docs
}

// WireGuard contains only the public portion of a single interface.
type WireGuard struct {
	ListenPort uint16  `yaml:"listenPort"`
	Peers      []peer  `yaml:"peers"`
	Routes     []route `yaml:"routes"`
}

// Plan uses only enrolled machines and the external members in this view.
// Each listening control plane has its own direct recovery route.
func Plan(t *intent.Tunnel, name string) (WireGuard, error) {
	return PlanVia(t, name, "")
}

func PlanVia(t *intent.Tunnel, name, relay string) (WireGuard, error) {
	var wg WireGuard
	own := t.Peers[name].Address
	keys := maps.Clone(t.External)
	if keys == nil {
		keys = map[string]string{}
	}
	for _, node := range t.Peers {
		keys[node.Address] = node.PublicKey
	}
	active := intent.Topology{}
	for ip := range keys {
		m, ok := t.Members[ip]
		if t.Members == nil {
			// Only unkeyed offline fixtures and low-level meshes use a single
			// implicit relay. Never synthesize a missing declared member.
			m.Address = ip
			if ip == t.Peers[t.Hub].Address {
				m.Endpoint, m.Relay = t.Endpoint, true
			}
		} else if !ok || m.Address != ip {
			return wg, errors.New("WireGuard peer has no matching NetworkMember")
		}
		active[ip] = m
	}
	links, err := active.LinksVia(own, relay)
	if err != nil {
		return wg, err
	}
	listen := active[own].Endpoint
	if listen == "" {
		listen = t.DefaultEndpoint
	}
	if listen == "" {
		listen = t.Endpoint
	}
	// An outbound-only secondary interface can use a kernel-assigned port.
	if listen != "" {
		ep, err := netip.ParseAddrPort(listen)
		if err != nil {
			return wg, err
		}
		wg.ListenPort = ep.Port()
	}
	for _, link := range links {
		p := peer{PublicKey: keys[link.Peer.Address], Endpoint: link.Peer.Endpoint, AllowedIPs: link.AllowedIPs}
		if p.Endpoint != "" {
			p.Keepalive = "25s"
		}
		wg.Peers = append(wg.Peers, p)
	}
	if t.RecoveryEndpoint(name) {
		wg.Peers = append(wg.Peers, peer{PublicKey: t.Operator.PublicKey, AllowedIPs: []string{t.Operator.Address + "/32"}})
	}
	for _, p := range wg.Peers {
		for _, dst := range p.AllowedIPs {
			r := route{Source: own, Destination: dst}
			ip := strings.TrimSuffix(dst, "/32")
			if _, member := active[ip]; !member && (t.Operator == nil || ip != t.Operator.Address) {
				r.Metric = RoutedMetric
			} else if _, external := t.External[ip]; external {
				r.Metric = ExternalMetric
			}
			wg.Routes = append(wg.Routes, r)
		}
	}
	return wg, nil
}

func (m Mesh) WireGuard(name string) (WireGuard, error) {
	t := intent.Tunnel{Hub: m.Hub, Endpoint: m.Endpoint.String(), DefaultEndpoint: m.DefaultEndpoint, Operator: m.Operator, Members: m.Members, External: m.External, Peers: map[string]intent.TunnelPeer{}}
	t.ControlPlanes = map[string]bool{}
	for id, n := range m.Nodes {
		t.ControlPlanes[id] = n.ControlPlane
		t.Peers[id] = intent.TunnelPeer{PublicKey: n.PublicKey, Address: n.Tunnel.String()}
	}
	return Plan(&t, name)
}

// Sources limits UDP ingress to direct endpoints unless an authenticated
// peer needs to initiate from an unknown address (including recovery).
func (wg WireGuard) Sources() []netip.Prefix {
	var sources []netip.Prefix
	for _, p := range wg.Peers {
		if p.Endpoint == "" {
			return []netip.Prefix{netip.PrefixFrom(netip.IPv4Unspecified(), 0)}
		}
		if ep, err := netip.ParseAddrPort(p.Endpoint); err == nil {
			sources = append(sources, host(ep.Addr()))
		}
	}
	return sources
}

func (m Mesh) firewall(name string, others []string, wg WireGuard) []document {
	docs := []document{{Kind: "NetworkDefaultActionConfig", Ingress: "block"}}
	allow := func(label, proto string, numbers []uint16, groups ...[]netip.Prefix) {
		var ranges []string
		for _, group := range groups {
			for _, p := range group {
				ranges = append(ranges, p.String())
			}
		}
		if len(ranges) == 0 {
			return
		}
		slices.Sort(ranges)
		var ingress []subnet
		for _, cidr := range slices.Compact(ranges) {
			ingress = append(ingress, subnet{cidr})
		}
		docs = append(docs, document{Kind: "NetworkRuleConfig", Name: "chomage-" + label, Selector: &ports{proto, numbers}, Ingress: ingress})
	}
	var nodes, control []netip.Prefix
	for _, other := range others {
		node := m.Nodes[other]
		nodes = append(nodes, host(node.Tunnel))
		if node.ControlPlane {
			control = append(control, host(node.Tunnel))
		}
	}
	if len(others) > 0 || m.Operator != nil {
		transport := m.TransportCIDRs
		if m.Operator != nil || name != m.Hub {
			transport = wg.Sources()
		}
		allow("wireguard", "udp", []uint16{wg.ListenPort}, transport)
		allow("overlay", "udp", []uint16{m.overlay()}, nodes)
		allow("kubelet", "tcp", []uint16{10250}, control)
	}
	if m.Nodes[name].ControlPlane {
		management := m.AdminCIDRs
		if m.Operator != nil && name != m.Hub && m.Members[m.Nodes[name].Tunnel.String()].Endpoint == "" {
			management = nil
		}
		allow("apid", "tcp", []uint16{constants.ApidPort}, control, management)
		allow("trustd", "tcp", []uint16{50001}, nodes)
		allow("etcd", "tcp", []uint16{2379, 2380}, control)
		var admins []netip.Prefix
		if m.AdminAPI {
			admins = management
		}
		allow("kube-api", "tcp", []uint16{constants.DefaultControlPlanePort}, nodes, m.PodCIDRs, m.APICIDRs, admins)
	} else {
		allow("apid", "tcp", []uint16{constants.ApidPort}, control)
	}
	return docs
}

// Render returns a complete strategic merge patch for a fresh generated
// machine config. Feed it directly to talosctl through a private pipe.
// The caller should clear the returned bytes after use.
func (m Mesh) Render(name string, privateKey []byte) ([]byte, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	n, ok := m.Nodes[name]
	if !ok {
		return nil, errors.New("unknown mesh node")
	}
	pub, err := PublicKey(privateKey)
	if err != nil || pub != n.PublicKey {
		return nil, errKey
	}
	others := slices.Sorted(maps.Keys(m.Nodes))
	others = slices.DeleteFunc(others, func(s string) bool { return s == name })
	docs := n.uplink()
	wg, err := m.WireGuard(name)
	if err != nil {
		return nil, err
	}
	docs = append(docs, document{Kind: "WireguardConfig", Name: tunnelLink, Up: true, MTU: m.mtu(),
		PrivateKey: base64.StdEncoding.EncodeToString(privateKey), ListenPort: wg.ListenPort,
		Addresses: []address{{host(n.Tunnel).String()}}, Peers: wg.Peers, Routes: wg.Routes})
	docs = append(docs, m.firewall(name, others, wg)...)
	return encodeNetwork(docs)
}

// BootNetwork gives the RAM installer one temporary peer. No cluster key,
// application network or public maintenance port belongs in the boot image.
func (n Node) BootNetwork(admin netip.Prefix, operator netip.Addr, port uint16, private []byte, public string) ([]byte, error) {
	if !operator.Is4() || !operator.IsPrivate() || !n.Tunnel.Is4() || !n.Tunnel.IsPrivate() ||
		n.Tunnel == operator || admin.Bits() != 32 || !admin.Addr().Is4() ||
		!intent.TunnelUDPPort(int(port)) || port == 4789 || n.MAC == "" || !n.validLink() {
		return nil, errors.New("invalid temporary installer network")
	}
	dst := host(operator).String()
	docs := append(n.uplink(),
		document{Kind: "WireguardConfig", Name: tunnelLink, Up: true, MTU: WireGuardMTU,
			PrivateKey: base64.StdEncoding.EncodeToString(private), ListenPort: port,
			Addresses: []address{{host(n.Tunnel).String()}},
			Peers:     []peer{{PublicKey: public, AllowedIPs: []string{dst}}},
			Routes:    []route{{Source: n.Tunnel.String(), Destination: dst}}},
		document{Kind: "NetworkDefaultActionConfig", Ingress: "block"},
		document{Kind: "NetworkRuleConfig", Name: "boot-wireguard",
			Selector: &ports{"udp", []uint16{port}}, Ingress: []subnet{{admin.String()}}},
		document{Kind: "NetworkRuleConfig", Name: "boot-maintenance",
			Selector: &ports{"tcp", []uint16{constants.ApidPort}}, Ingress: []subnet{{dst}}},
	)
	return encodeNetwork(docs)
}

func encodeNetwork(docs []document) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString("---\n")
	w := yaml.NewEncoder(&buf)
	w.SetIndent(2)
	for _, doc := range docs {
		doc.APIVersion = "v1alpha1"
		if w.Encode(doc) != nil {
			clear(buf.Bytes())
			return nil, errors.New("cannot encode Talos network documents")
		}
	}
	if w.Close() != nil {
		clear(buf.Bytes())
		return nil, errors.New("cannot finalize Talos network documents")
	}
	return buf.Bytes(), nil
}
