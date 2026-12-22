package networking

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"net/netip"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/networking/plan"
)

var (
	addr   = netip.MustParseAddr
	prefix = netip.MustParsePrefix
)

func example(t testing.TB) (Mesh, map[string][]byte) {
	t.Helper()
	m := Mesh{
		Hub: "hub", Endpoint: netip.MustParseAddrPort("192.0.2.10:51820"),
		AdminCIDRs:     []netip.Prefix{prefix("203.0.113.8/32")},
		APICIDRs:       []netip.Prefix{prefix("10.55.0.0/28")},
		PodCIDRs:       []netip.Prefix{prefix("10.244.0.0/16")},
		TransportCIDRs: []netip.Prefix{prefix("198.51.100.40/32"), prefix("203.0.113.17/32")},
		Members: networkplan.Topology{
			"10.68.0.1": {Address: "10.68.0.1", Machine: "hub", Endpoint: "192.0.2.10:51820", Relay: true},
			"10.68.0.2": {Address: "10.68.0.2", Machine: "nat"},
			"10.68.0.3": {Address: "10.68.0.3", Machine: "metal"},
		},
		Nodes: map[string]Node{
			"hub":   {Link: "ens3", ControlPlane: true, IPv4: prefix("192.0.2.10/32"), Gateway4: addr("192.0.2.254"), IPv6: prefix("2001:db8:18::10/128"), Gateway6: addr("fe80::1"), Resolvers: []netip.Addr{addr("192.0.2.53"), addr("2001:db8:18::53")}, Tunnel: addr("10.68.0.1")},
			"nat":   {Link: "eth0", DHCP4: true, Tunnel: addr("10.68.0.2")},
			"metal": {Link: "enp2s0", IPv4: prefix("192.168.10.17/24"), Gateway4: addr("192.168.10.1"), Tunnel: addr("10.68.0.3")},
		},
	}
	keys := map[string][]byte{}
	for name, n := range m.Nodes {
		key := make([]byte, 32)
		rand.Read(key)
		public, err := PublicKey(key)
		if err != nil {
			t.Fatal(err)
		}
		n.PublicKey = public
		m.Nodes[name] = n
		keys[name] = key
	}
	return m, keys
}

func hubOnly(t testing.TB) (Mesh, map[string][]byte) {
	t.Helper()
	m, keys := example(t)
	hub := m.Nodes[m.Hub]
	m.Nodes = map[string]Node{m.Hub: {
		Link: hub.Link, DHCP4: true, ControlPlane: true, PublicKey: hub.PublicKey, Tunnel: hub.Tunnel,
	}}
	m.TransportCIDRs, m.APICIDRs = nil, nil
	return m, keys
}

func TestRefuseUnsafeLoneHub(t *testing.T) {
	for name, change := range map[string]func(*Mesh){
		"no node":     func(m *Mesh) { m.Nodes = nil },
		"missing hub": func(m *Mesh) { m.Hub = "" },
		"worker": func(m *Mesh) {
			n := m.Nodes[m.Hub]
			n.ControlPlane = false
			m.Nodes[m.Hub] = n
		},
		"transport with no peer": func(m *Mesh) { m.TransportCIDRs = []netip.Prefix{prefix("198.51.100.40/32")} },
		"missing endpoint":       func(m *Mesh) { m.Endpoint = netip.AddrPort{} },
		"no admin":               func(m *Mesh) { m.AdminAPI = true; m.AdminCIDRs = nil },
		"no pods":                func(m *Mesh) { m.PodCIDRs = nil },
		"wide administrator":     func(m *Mesh) { m.AdminAPI = true; m.AdminCIDRs = []netip.Prefix{prefix("10.55.9.0/24")} },
	} {
		t.Run(name, func(t *testing.T) {
			m, keys := hubOnly(t)
			change(&m)
			if b, err := m.Render("hub", keys["hub"]); err == nil || b != nil {
				t.Fatal("unsafe lone hub accepted")
			}
		})
	}
}

func TestRender(t *testing.T) {
	m, keys := example(t)
	for _, name := range []string{"hub", "nat", "metal"} {
		b, err := m.Render(name, keys[name])
		if err != nil {
			t.Fatal(err)
		}
		again, err := m.Render(name, keys[name])
		if err != nil || !bytes.Equal(b, again) {
			t.Fatal("unstable rendering")
		}
	}
}

func TestRefuseAmbiguousTopology(t *testing.T) {
	bad := map[string]func(*Mesh){
		"missing hub":                 func(m *Mesh) { m.Hub = "unknown" },
		"no admin":                    func(m *Mesh) { m.AdminCIDRs = nil },
		"wide admin":                  func(m *Mesh) { m.AdminCIDRs = []netip.Prefix{prefix("0.0.0.0/0")} },
		"wide ipv6 admin":             func(m *Mesh) { m.AdminCIDRs = []netip.Prefix{prefix("::/0")} },
		"public admin range":          func(m *Mesh) { m.AdminCIDRs = []netip.Prefix{prefix("203.0.113.0/24")} },
		"public API":                  func(m *Mesh) { m.APICIDRs = []netip.Prefix{prefix("203.0.113.17/32")} },
		"partially private API":       func(m *Mesh) { m.APICIDRs = []netip.Prefix{prefix("10.0.0.0/7")} },
		"no pod source":               func(m *Mesh) { m.PodCIDRs = nil },
		"pod with host bits":          func(m *Mesh) { m.PodCIDRs = []netip.Prefix{prefix("10.244.0.1/16")} },
		"overlapping sources":         func(m *Mesh) { m.AdminCIDRs = append(m.AdminCIDRs, m.AdminCIDRs[0]) },
		"pod management overlap":      func(m *Mesh) { m.AdminCIDRs = m.PodCIDRs },
		"management identity overlap": func(m *Mesh) { m.AdminCIDRs = []netip.Prefix{prefix("10.68.0.1/32")} },
		"pod underlay overlap":        func(m *Mesh) { m.PodCIDRs = []netip.Prefix{prefix("192.168.10.0/24")} },
		"no transport source":         func(m *Mesh) { m.TransportCIDRs = nil },
		"wide transport source":       func(m *Mesh) { m.TransportCIDRs = []netip.Prefix{prefix("0.0.0.0/0")} },
		"wrong transport family":      func(m *Mesh) { m.TransportCIDRs = []netip.Prefix{prefix("2001:db8:1::9/128")} },
		"worker is endpoint": func(m *Mesh) {
			n := m.Nodes["metal"]
			n.IPv4 = prefix("192.0.2.10/24")
			n.Gateway4 = addr("192.0.2.1")
			m.Nodes["metal"] = n
		},
		"local hub endpoint":     func(m *Mesh) { m.Endpoint = netip.MustParseAddrPort("127.0.0.1:51820") },
		"private hub endpoint":   func(m *Mesh) { m.Endpoint = netip.MustParseAddrPort("192.168.0.1:51820") },
		"zero port":              func(m *Mesh) { m.Endpoint = netip.MustParseAddrPort("192.0.2.10:0") },
		"host DNS collision":     func(m *Mesh) { m.Endpoint = netip.MustParseAddrPort("192.0.2.10:53") },
		"DHCP collision":         func(m *Mesh) { m.Endpoint = netip.MustParseAddrPort("192.0.2.10:68") },
		"host DNS versus VXLAN":  func(m *Mesh) { m.OverlayPort = 53 },
		"overlay port collision": func(m *Mesh) { m.OverlayPort = m.Endpoint.Port() },
		"unbounded mtu":          func(m *Mesh) { m.MTU = 65535 },
	}
	for name, mutate := range bad {
		t.Run(name, func(t *testing.T) {
			m, keys := example(t)
			mutate(&m)
			if b, err := m.Render("hub", keys["hub"]); err == nil || b != nil {
				t.Fatal("unsafe topology rendered")
			}
		})
	}
}

func TestRefuseInvalidNodes(t *testing.T) {
	bad := map[string]func(*Node){
		"unsafe link":               func(n *Node) { n.Link = "eth0\nprivateKey: secret" },
		"reserved link":             func(n *Node) { n.Link = tunnelLink },
		"missing address":           func(n *Node) { n.IPv4 = netip.Prefix{} },
		"dhcp and static":           func(n *Node) { n.DHCP4 = true },
		"wrong gateway family":      func(n *Node) { n.Gateway4 = n.Gateway6 },
		"missing IPv6 gateway":      func(n *Node) { n.Gateway6 = netip.Addr{} },
		"stray IPv6 gateway":        func(n *Node) { n.IPv6 = netip.Prefix{} },
		"mapped IPv6":               func(n *Node) { n.IPv6 = prefix("::ffff:192.0.2.10/128") },
		"self gateway":              func(n *Node) { n.Gateway4 = n.IPv4.Addr() },
		"network address":           func(n *Node) { n.IPv4 = prefix("192.0.2.0/24") },
		"broadcast address":         func(n *Node) { n.IPv4 = prefix("192.0.2.255/24") },
		"broadcast gateway":         func(n *Node) { n.IPv4 = prefix("192.0.2.10/24"); n.Gateway4 = addr("192.0.2.255") },
		"unusable resolver":         func(n *Node) { n.Resolvers = []netip.Addr{addr("::1")} },
		"duplicate resolver":        func(n *Node) { n.Resolvers = append(n.Resolvers, n.Resolvers[0]) },
		"resolver in tunnel":        func(n *Node) { n.Resolvers = []netip.Addr{n.Tunnel} },
		"no control plane":          func(n *Node) { n.ControlPlane = false },
		"public tunnel":             func(n *Node) { n.Tunnel = addr("198.51.100.1") },
		"duplicate tunnel":          func(n *Node) { n.Tunnel = addr("10.68.0.2") },
		"tunnel in physical subnet": func(n *Node) { n.Tunnel = addr("192.168.10.20") },
		"no peer key":               func(n *Node) { n.PublicKey = "" },
		"low order key":             func(n *Node) { n.PublicKey = base64.StdEncoding.EncodeToString(make([]byte, 32)) },
		"malformed key":             func(n *Node) { n.PublicKey = strings.Repeat("!", 44) },
	}
	for name, mutate := range bad {
		t.Run(name, func(t *testing.T) {
			m, keys := example(t)
			n := m.Nodes["hub"]
			mutate(&n)
			m.Nodes["hub"] = n
			if b, err := m.Render("nat", keys["nat"]); err == nil || b != nil {
				t.Fatal("unsafe remote node accepted")
			}
		})
	}
}

func TestKeyCustody(t *testing.T) {
	m, keys := example(t)
	before := bytes.Clone(keys["hub"])
	if _, err := m.Render("hub", keys["hub"]); err != nil || !bytes.Equal(before, keys["hub"]) {
		t.Fatal("caller key modified")
	}
	for _, key := range [][]byte{nil, keys["nat"], make([]byte, 32), make([]byte, 33), []byte("synthetic-secret-marker")} {
		b, err := m.Render("hub", key)
		if err == nil || b != nil || strings.Contains(err.Error(), "synthetic-secret-marker") || strings.Contains(err.Error(), m.Nodes["hub"].PublicKey) {
			t.Fatal("invalid key accepted or leaked")
		}
	}
	if b, err := m.Render("../unknown", keys["hub"]); err == nil || b != nil {
		t.Fatal("unknown target accepted")
	}
	n := m.Nodes["nat"]
	n.PublicKey = m.Nodes["hub"].PublicKey
	m.Nodes["nat"] = n
	if m.Validate() == nil {
		t.Fatal("duplicate key accepted")
	}
}
