package networking

import (
	"bytes"
	"crypto/rand"
	"maps"
	"net/netip"
	"slices"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
)

func operatorMesh(t testing.TB) (Mesh, map[string][]byte) {
	t.Helper()
	m, keys := example(t)
	key := make([]byte, 32)
	rand.Read(key)
	public, err := PublicKey(key)
	if err != nil {
		t.Fatal(err)
	}
	keys["operator"] = key
	t.Cleanup(func() { clear(key) })
	m.Operator = &intent.TunnelPeer{PublicKey: public, Address: "10.68.0.254"}
	m.AdminCIDRs = []netip.Prefix{prefix("10.68.0.254/32")}
	m.AdminAPI = true
	m.APICIDRs, m.TransportCIDRs = nil, nil
	return m, keys
}

func checkOperatorHub(t *testing.T, m Mesh, docs map[string]document, rules map[string]string) {
	t.Helper()
	want := map[string]string{
		"udp/51820": "[0.0.0.0/0]",
		"tcp/50000": "[10.68.0.254/32]",
		"tcp/6443":  "[10.244.0.0/16 10.68.0.254/32]",
	}
	var identities []peer
	if len(m.Nodes) > 1 {
		want["udp/4789"] = "[10.68.0.2/32 10.68.0.3/32]"
		want["tcp/50001"] = "[10.68.0.2/32 10.68.0.3/32]"
		want["tcp/6443"] = "[10.244.0.0/16 10.68.0.2/32 10.68.0.254/32 10.68.0.3/32]"
		identities = append(identities,
			peer{PublicKey: m.Nodes["nat"].PublicKey, AllowedIPs: []string{"10.68.0.2/32"}},
			peer{PublicKey: m.Nodes["metal"].PublicKey, AllowedIPs: []string{"10.68.0.3/32"}},
		)
	}
	identities = append(identities, peer{PublicKey: m.Operator.PublicKey, AllowedIPs: []string{"10.68.0.254/32"}})
	if !maps.Equal(rules, want) {
		t.Fatal("unexpected operator hub ingress")
	}
	wg := docs["WireguardConfig"]
	if wg.Name != "wg0" || !wg.Up || wg.MTU != 1420 || wg.ListenPort != 51820 ||
		!slices.Equal(wg.Addresses, []address{{"10.68.0.1/32"}}) ||
		len(wg.Peers) != len(identities) || len(wg.Routes) != len(identities) {
		t.Fatal("unexpected operator hub listener, peers or routes")
	}
	for i, expected := range identities {
		got := wg.Peers[i]
		if got.PublicKey != expected.PublicKey || got.Endpoint != "" || got.Keepalive != "" ||
			!slices.Equal(got.AllowedIPs, expected.AllowedIPs) ||
			wg.Routes[i] != (route{Destination: expected.AllowedIPs[0], Source: "10.68.0.1"}) {
			t.Fatal("hub must learn each authenticated endpoint and limit each key to its own host route")
		}
	}
}

func TestOperatorHub(t *testing.T) {
	m, keys := operatorMesh(t)
	docs, rules := inspectPatch(t, m, m.Hub, keys)
	checkOperatorHub(t, m, docs, rules)
	m.Nodes = map[string]Node{m.Hub: m.Nodes[m.Hub]}
	docs, rules = inspectPatch(t, m, m.Hub, keys)
	checkOperatorHub(t, m, docs, rules)
	if b, err := m.Render(m.Hub, keys["operator"]); err == nil || b != nil {
		t.Fatal("accepted the operator private key as the hub key")
	}
}

func TestOperatorAbsentFromSpokes(t *testing.T) {
	m, keys := operatorMesh(t)
	legacy := m
	legacy.Operator = nil
	legacy.AdminCIDRs = []netip.Prefix{prefix("203.0.113.8/32")}
	legacy.TransportCIDRs = []netip.Prefix{prefix("198.51.100.40/32")}
	for _, name := range []string{"nat", "metal"} {
		before, err := legacy.Render(name, keys[name])
		if err != nil {
			t.Fatal(err)
		}
		defer clear(before)
		after, err := m.Render(name, keys[name])
		if err != nil {
			t.Fatal(err)
		}
		defer clear(after)
		if !bytes.Equal(before, after) || bytes.Contains(after, []byte(m.Operator.PublicKey)) || bytes.Contains(after, []byte(m.Operator.Address)) {
			t.Fatal("operator access changed a spoke")
		}
		_, rules := inspectPatch(t, m, name, keys)
		if rules["udp/51820"] != "[192.0.2.10/32]" || rules["tcp/50000"] != "[10.68.0.1/32]" || rules["tcp/10250"] != "[10.68.0.1/32]" {
			t.Fatal("unexpected operator spoke ingress")
		}
	}
}

func TestOperatorRequiresDedicatedIdentityAndRestrictedAPIs(t *testing.T) {
	assign := func(ip string) func(*Mesh) {
		return func(m *Mesh) {
			m.Operator.Address = ip
			m.AdminCIDRs[0] = host(addr(ip))
		}
	}
	for name, change := range map[string]func(*Mesh){
		"public operator":        assign("198.51.100.18"),
		"IPv6 operator":          assign("fd00::7"),
		"pod operator":           assign("10.244.0.254"),
		"node operator":          assign("10.68.0.2"),
		"physical range":         assign("192.168.10.254"),
		"gateway":                func(m *Mesh) { n := m.Nodes["hub"]; n.Gateway4 = addr(m.Operator.Address); m.Nodes["hub"] = n },
		"resolver":               func(m *Mesh) { m.Nodes["hub"].Resolvers[0] = addr(m.Operator.Address) },
		"invalid key":            func(m *Mesh) { m.Operator.PublicKey = "" },
		"node key":               func(m *Mesh) { m.Operator.PublicKey = m.Nodes["metal"].PublicKey },
		"operator source":        func(m *Mesh) { m.Operator.Source = "203.0.113.8" },
		"transport sources":      func(m *Mesh) { m.TransportCIDRs = []netip.Prefix{prefix("203.0.113.8/32")} },
		"nonpublic transport":    func(m *Mesh) { m.Endpoint = netip.MustParseAddrPort("100.64.1.1:51820") },
		"IPv6 transport":         func(m *Mesh) { m.Endpoint = netip.MustParseAddrPort("[2001:db8:18::10]:51820") },
		"second control plane":   func(m *Mesh) { n := m.Nodes["nat"]; n.ControlPlane = true; m.Nodes["nat"] = n },
		"worker hub":             func(m *Mesh) { m.Hub = "nat" },
		"missing administrator":  func(m *Mesh) { m.AdminCIDRs = nil },
		"wrong administrator":    func(m *Mesh) { m.AdminCIDRs[0] = prefix("203.0.113.8/32") },
		"wide administrator":     func(m *Mesh) { m.AdminCIDRs[0] = prefix("10.68.0.254/31") },
		"second administrator":   func(m *Mesh) { m.AdminCIDRs = append(m.AdminCIDRs, prefix("203.0.113.8/32")) },
		"missing Kubernetes API": func(m *Mesh) { m.AdminAPI = false },
		"extra API range":        func(m *Mesh) { m.APICIDRs = []netip.Prefix{prefix("10.44.0.0/24")} },
		"wrong pod range":        func(m *Mesh) { m.PodCIDRs[0] = prefix("10.44.0.0/16") },
		"extra pod range":        func(m *Mesh) { m.PodCIDRs = append(m.PodCIDRs, prefix("10.44.0.0/16")) },
	} {
		t.Run(name, func(t *testing.T) {
			m, keys := operatorMesh(t)
			change(&m)
			if b, err := m.Render("metal", keys["metal"]); err == nil || b != nil {
				t.Fatal("accepted invalid operator topology")
			}
		})
	}
}

func TestOperatorOnEachListeningControlPlane(t *testing.T) {
	m, keys := operatorMesh(t)
	other := m.Nodes["nat"]
	other.ControlPlane = true
	m.Nodes["nat"] = other
	m.Members = intent.Topology{
		"10.68.0.1": {Address: "10.68.0.1", Endpoint: m.Endpoint.String()},
		"10.68.0.2": {Address: "10.68.0.2", Endpoint: "192.0.2.11:51999"},
		"10.68.0.3": {Address: "10.68.0.3", Endpoint: "192.0.2.12:51999"},
	}
	docs, rules := inspectPatch(t, m, "nat", keys)
	wg := docs["WireguardConfig"]
	if len(wg.Peers) != 3 || wg.Peers[2].PublicKey != m.Operator.PublicKey ||
		!slices.Equal(wg.Peers[2].AllowedIPs, []string{"10.68.0.254/32"}) ||
		rules["tcp/50000"] != "[10.68.0.1/32 10.68.0.254/32]" || rules["tcp/2379"] != "[10.68.0.1/32]" {
		t.Fatal("second endpoint did not isolate recovery and control plane access")
	}
	docs, rules = inspectPatch(t, m, "metal", keys)
	if len(docs["WireguardConfig"].Peers) != 2 || rules["tcp/50000"] != "[10.68.0.1/32 10.68.0.2/32]" {
		t.Fatal("worker endpoint received recovery access")
	}
}
