package networking

import (
	"bytes"
	"encoding/base64"
	"errors"
	"maps"
	"net/netip"
	"slices"

	"go.yaml.in/yaml/v3"
)

type address struct {
	Address string `yaml:"address"`
}
type route struct {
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
	APIVersion  string    `yaml:"apiVersion"`
	Kind        string    `yaml:"kind"`
	Name        string    `yaml:"name,omitempty"`
	Up          bool      `yaml:"up,omitempty"`
	MTU         uint16    `yaml:"mtu,omitempty"`
	Addresses   []address `yaml:"addresses,omitempty"`
	Routes      []route   `yaml:"routes,omitempty"`
	ClientID    string    `yaml:"clientIdentifier,omitempty"`
	Nameservers []address `yaml:"nameservers,omitempty"`
	PrivateKey  string    `yaml:"privateKey,omitempty"`
	ListenPort  uint16    `yaml:"listenPort,omitempty"`
	Peers       []peer    `yaml:"peers,omitempty"`
	Selector    *ports    `yaml:"portSelector,omitempty"`
	Ingress     any       `yaml:"ingress,omitempty"`
}

func host(a netip.Addr) netip.Prefix { return netip.PrefixFrom(a, a.BitLen()) }

func (n Node) uplink() []document {
	link := document{Kind: "LinkConfig", Name: n.Link, Up: true}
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
	docs := []document{link}
	if n.DHCP4 {
		docs = append(docs, document{Kind: "DHCPv4Config", Name: n.Link, ClientID: "mac"})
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

func (m Mesh) tunnel(name string, privateKey []byte, others []string) document {
	n := m.Nodes[name]
	wg := document{Kind: "WireguardConfig", Name: tunnelLink, Up: true, MTU: m.mtu(),
		PrivateKey: base64.StdEncoding.EncodeToString(privateKey), ListenPort: m.Endpoint.Port(),
		Addresses: []address{{host(n.Tunnel).String()}},
	}
	var routes []string
	for _, other := range others {
		node := m.Nodes[other]
		prefix := host(node.Tunnel).String()
		wg.Routes = append(wg.Routes, route{Destination: prefix, Source: n.Tunnel.String()})
		if name == m.Hub {
			// The listening hub learns the NATed endpoint from the peer's
			// authenticated handshake. Each spoke may source only its own IP.
			wg.Peers = append(wg.Peers, peer{PublicKey: node.PublicKey, AllowedIPs: []string{prefix}})
		} else {
			routes = append(routes, prefix)
		}
	}
	if name != m.Hub {
		wg.Peers = []peer{{PublicKey: m.Nodes[m.Hub].PublicKey, Endpoint: m.Endpoint.String(), Keepalive: "25s", AllowedIPs: routes}}
	} else if m.Operator != nil {
		// The operator initiates the handshake and may roam. Only the hub
		// learns its endpoint or has a route to its private address.
		prefix := m.AdminCIDRs[0].String()
		wg.Peers = append(wg.Peers, peer{PublicKey: m.Operator.PublicKey, AllowedIPs: []string{prefix}})
		wg.Routes = append(wg.Routes, route{Destination: prefix, Source: n.Tunnel.String()})
	}
	return wg
}

func (m Mesh) firewall(name string, others []string) []document {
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
		if name != m.Hub {
			transport = []netip.Prefix{host(m.Endpoint.Addr())}
		} else if m.Operator != nil {
			transport = []netip.Prefix{netip.PrefixFrom(netip.IPv4Unspecified(), 0)}
		}
		allow("wireguard", "udp", []uint16{m.Endpoint.Port()}, transport)
		allow("overlay", "udp", []uint16{m.overlay()}, nodes)
		allow("kubelet", "tcp", []uint16{10250}, control)
	}
	if m.Nodes[name].ControlPlane {
		allow("apid", "tcp", []uint16{50000}, control, m.AdminCIDRs)
		allow("trustd", "tcp", []uint16{50001}, nodes)
		allow("etcd", "tcp", []uint16{2379, 2380}, control)
		var admins []netip.Prefix
		if m.AdminAPI {
			admins = m.AdminCIDRs
		}
		allow("kube-api", "tcp", []uint16{6443}, nodes, m.PodCIDRs, m.APICIDRs, admins)
	} else {
		allow("apid", "tcp", []uint16{50000}, control)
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
	docs = append(docs, m.tunnel(name, privateKey, others))
	docs = append(docs, m.firewall(name, others)...)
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
