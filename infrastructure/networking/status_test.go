package networking

import (
	"net/netip"
	"slices"
	"testing"

	"github.com/theking90000/chomage/applications/networking/plan"
)

func TestDefaultUplink(t *testing.T) {
	nic := LinkStatus{HardwareAddr: "02:00:00:00:11:22", Type: "ether", OperationalState: "up", Index: 2}
	links := map[string]LinkStatus{"ens3": nic}
	def := RouteStatus{Family: "inet4", Table: "main", Type: "unicast", OutLinkName: "ens3", OutLinkIndex: 2}
	for _, dst := range []netip.Prefix{{}, netip.MustParsePrefix("0.0.0.0/0")} {
		def.Dst = &dst
		got, err := DefaultUplink(links, map[string]RouteStatus{"default": def, "v6": {Family: "inet6", Table: "main"}})
		if err != nil || got != "ens3" {
			t.Fatal("default route", got, err)
		}
	}
	for _, edit := range []func(*RouteStatus, *LinkStatus){
		func(r *RouteStatus, _ *LinkStatus) { r.Table = "local" },
		func(r *RouteStatus, _ *LinkStatus) { r.OutLinkIndex++ },
		func(r *RouteStatus, _ *LinkStatus) { r.Dst = nil },
		func(r *RouteStatus, _ *LinkStatus) { r.OutLinkName = "missing" },
		func(_ *RouteStatus, l *LinkStatus) { l.Kind = "veth" },
		func(_ *RouteStatus, l *LinkStatus) { l.OperationalState = "down" },
		func(_ *RouteStatus, l *LinkStatus) { l.PermanentAddr = "02:00:00:00:11:23" },
	} {
		r, l := def, nic
		edit(&r, &l)
		if _, err := DefaultUplink(map[string]LinkStatus{"ens3": l}, map[string]RouteStatus{"default": r}); err == nil {
			t.Fatal("accepted inconsistent default route", r, l)
		}
	}
	if _, err := DefaultUplink(links, map[string]RouteStatus{"first": def, "second": def}); err == nil {
		t.Fatal("selected among multiple default routes")
	}
}

func TestPhysicalUplink(t *testing.T) {
	const mac = "02:00:00:00:11:22"
	nic := LinkStatus{HardwareAddr: mac, PermanentAddr: mac, Alias: UplinkAlias, Type: "ether", OperationalState: "up"}
	links := map[string]LinkStatus{"ens3": nic}
	if name, err := PhysicalUplink(links, mac, "eth0"); name != "ens3" || err != nil {
		t.Fatal("renamed NIC rejected", err)
	}
	for _, change := range []func(*LinkStatus){
		func(l *LinkStatus) { l.Alias = "" },
		func(l *LinkStatus) { l.PermanentAddr = "02:00:00:00:11:23" },
		func(l *LinkStatus) { l.OperationalState = "down" },
		func(l *LinkStatus) { l.Kind = "dummy" },
	} {
		bad := nic
		change(&bad)
		links["ens3"] = bad
		if _, err := PhysicalUplink(links, mac, "eth0"); err == nil {
			t.Fatal("accepted unverifiable uplink")
		}
	}
	links["ens3"], links["ens4"] = nic, nic
	if _, err := PhysicalUplink(links, mac, "eth0"); err == nil {
		t.Fatal("accepted ambiguous uplink")
	}
}

func TestBoundPeerStatus(t *testing.T) {
	m, keys := example(t)
	for _, k := range keys {
		defer clear(k)
	}
	net := &networkplan.ResolvedNetwork{Members: m.Members, Name: "backbone", Endpoint: m.Endpoint.String(), Hub: m.Hub, Subnet: "10.68.0.0/24", Peers: make(map[string]networkplan.WireGuardPeer)}
	for id, n := range m.Nodes {
		net.Peers[id] = networkplan.WireGuardPeer{PublicKey: n.PublicKey, Address: n.Tunnel.String()}
	}
	hub := []PeerStatus{
		{PublicKey: m.Nodes["nat"].PublicKey, Endpoint: "198.51.100.40:35472", PersistentKeepaliveInterval: "0s", AllowedIPs: []string{"10.68.0.2/32"}},
		{PublicKey: m.Nodes["metal"].PublicKey, Endpoint: "", PersistentKeepaliveInterval: "0s", AllowedIPs: []string{"10.68.0.3/32"}},
	}
	nat := []PeerStatus{{PublicKey: m.Nodes["hub"].PublicKey, Endpoint: net.Endpoint, PersistentKeepaliveInterval: "25s", AllowedIPs: []string{"10.68.0.3/32", "10.68.0.1/32"}}}
	if CheckPeers(net, "hub", hub) != nil || CheckPeers(net, "nat", nat) != nil {
		t.Fatal("wrong hub or NAT status")
	}
	hub[0].Endpoint = "198.51.100.40:17282"
	if CheckPeers(net, "hub", hub) != nil {
		t.Fatal("legitimate change of NAT source port")
	}
	changed := slices.Clone(nat)
	changed[0].Endpoint = "198.51.100.41:17282"
	if CheckPeers(net, "nat", changed) == nil {
		t.Fatal("accepted a different configured endpoint")
	}
	if nat[0].AllowedIPs[0] != "10.68.0.3/32" {
		t.Fatal("modified evidence")
	}
	for _, scope := range []string{"hub", "nat"} {
		peers := hub
		if scope == "nat" {
			peers = nat
		}
		if CheckPeers(net, scope, nil) == nil || CheckPeers(net, scope, peers[:len(peers)-1]) == nil {
			t.Fatal("missing peer")
		}
		for _, edit := range []func(*PeerStatus){
			func(x *PeerStatus) { x.PublicKey = m.Nodes[scope].PublicKey },
			func(x *PeerStatus) { x.AllowedIPs = []string{"0.0.0.0/0"} },
			func(x *PeerStatus) { x.PresharedKeyConfigured = true },
			func(x *PeerStatus) { x.PersistentKeepaliveInterval = "10s" },
			func(x *PeerStatus) { x.Endpoint = "invalid" },
		} {
			changed := slices.Clone(peers)
			edit(&changed[0])
			if CheckPeers(net, scope, changed) == nil {
				t.Fatal("accepted incorrect peer", scope)
			}
		}
	}
	if CheckPeers(net, "hub", []PeerStatus{hub[0], hub[0]}) == nil || CheckPeers(net, "unknown", nat) == nil {
		t.Fatal("unknown peer")
	}
}
