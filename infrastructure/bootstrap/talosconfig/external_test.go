package talosconfig

import (
	"bytes"
	"encoding/base64"
	"net/netip"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/networking"
)

func TestExternalPeerChangesPreserveRecovery(t *testing.T) {
	c, err := instance.Load("../../../tests/fixtures/offline/chomage.yaml")
	must(t, err)
	c.GitOps = &coreapi.GitOps{Repository: "ssh://git@git.example.org/group/platform.git", Branch: "main"}
	public := func(b byte) string {
		key, e := networking.PublicKey(bytes.Repeat([]byte{b}, 32))
		must(t, e)
		return key
	}
	hub := networkplan.WireGuardPeer{Address: "10.68.0.1", PublicKey: public(1)}
	op := networkplan.WireGuardPeer{Address: "10.68.0.254", PublicKey: public(2)}
	c.Tunnel = &networkplan.ResolvedNetwork{Name: "backbone", Endpoint: "192.0.2.10:51820", Subnet: "10.68.0.0/24", Hub: "beacon", Peers: map[string]networkplan.WireGuardPeer{"beacon": hub}, Operator: &op}
	c.Tunnel.Members = networkplan.Topology{
		hub.Address:   {Address: hub.Address, Machine: "beacon", Endpoint: c.Tunnel.Endpoint},
		"10.68.0.253": {Address: "10.68.0.253"},
	}
	add := map[string]string{"10.68.0.253": public(3)}
	c.Tunnel.External = add
	must(t, c.Validate())
	peers := []networking.PeerStatus{
		{PublicKey: op.PublicKey, AllowedIPs: []string{op.Address + "/32"}, PersistentKeepaliveInterval: "0s"},
		{PublicKey: public(3), AllowedIPs: []string{"10.68.0.253/32"}, PersistentKeepaliveInterval: "0s"},
	}
	route := func(dst string, metric uint32) networking.RouteStatus {
		prefix := netip.MustParsePrefix(dst)
		return networking.RouteStatus{Family: "inet4", Table: "main", Type: "unicast", Scope: "link", Protocol: "static", Dst: &prefix, OutLinkName: "wg0", OutLinkIndex: 3, Src: netip.MustParseAddr(hub.Address), Priority: metric}
	}
	routes := map[string]networking.RouteStatus{"inet4//10.68.0.254/32/1024": route("10.68.0.254/32", 1024), "inet4//10.68.0.253/32/2048": route("10.68.0.253/32", 2048)}
	observed, e := networking.ObservedWireGuard(c.Tunnel, "beacon", networking.LinkStatus{Index: 3, Wireguard: &networking.WireguardStatus{ListenPort: 51820, Peers: peers}}, routes)
	if e != nil || networking.CheckPeers(c.Tunnel, "beacon", peers) != nil || !networking.RoutesMatch(c.Tunnel, "beacon", 3, routes) {
		t.Fatal("failed to verify peer and route", e)
	}
	raw, err := encode([]object{
		{"version": "v1alpha1", "machine": object{"type": "controlplane"}, "cluster": object{}},
		kind("HostnameConfig", object{"hostname": c.Machines["beacon"].Hostname}),
		wireRule(*observed),
		kind("WireguardConfig", object{"name": "wg0", "up": true, "mtu": 1420, "listenPort": 51820, "privateKey": base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)),
			"addresses": []object{{"address": hub.Address + "/32"}},
			"peers":     []object{{"publicKey": op.PublicKey, "allowedIPs": []string{op.Address + "/32"}}},
			"routes":    []object{{"destination": op.Address + "/32", "source": hub.Address}}}),
	})
	must(t, err)
	initial := *c.Tunnel
	initial.External = nil
	plan, e := networking.Plan(&initial, "beacon")
	must(t, e)
	with, err := WithNetworks(raw, c, "beacon", &plan, nil)
	must(t, err)
	if same, e := WithNetworks(with, c, "beacon", observed, nil); same != nil || e != nil {
		t.Fatal("unexpected second edit", e)
	}
	c.Tunnel.External = map[string]string{"10.68.0.253": public(4)}
	rotated, err := WithNetworks(with, c, "beacon", observed, nil)
	must(t, err)
	c.Tunnel.External = nil
	if _, e := WithNetworks(rotated, c, "beacon", observed, nil); e == nil {
		t.Fatal("stale observation accepted")
	}
	foreign := bytes.Replace(with, []byte("metric: 2048"), []byte("metric: 1024"), 1)
	if _, e := WithNetworks(foreign, c, "beacon", observed, nil); e == nil {
		t.Fatal("foreign route accepted")
	}
	removed, err := WithNetworks(with, c, "beacon", observed, nil)
	must(t, err)
	if !bytes.Equal(removed, raw) {
		t.Fatal("original recovery configuration changed")
	}
}
