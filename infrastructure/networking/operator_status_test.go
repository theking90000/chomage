package networking

import (
	"slices"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
)

func TestOnlyTheEnrolledOperatorCanRoam(t *testing.T) {
	m, keys := example(t)
	for _, k := range keys {
		defer clear(k)
	}
	op := intent.TunnelPeer{PublicKey: m.Nodes["metal"].PublicKey, Address: "10.68.0.254"}
	hub := intent.TunnelPeer{PublicKey: m.Nodes["hub"].PublicKey, Address: "10.68.0.1"}
	spoke := intent.TunnelPeer{PublicKey: m.Nodes["nat"].PublicKey, Address: "10.68.0.2", Source: "198.51.100.40"}
	network := &intent.Tunnel{
		Endpoint: m.Endpoint.String(), Subnet: "10.68.0.0/24", Hub: "hub", Operator: &op,
		Peers: map[string]intent.TunnelPeer{"hub": hub, "nat": spoke},
	}
	peers := []PeerStatus{
		{PublicKey: op.PublicKey, PersistentKeepaliveInterval: "0s", AllowedIPs: []string{op.Address + "/32"}},
		{PublicKey: spoke.PublicKey, Endpoint: "198.51.100.40:9876", PersistentKeepaliveInterval: "0s", AllowedIPs: []string{spoke.Address + "/32"}},
	}
	for _, endpoint := range []string{"", "198.51.100.40:9877", "203.0.113.11:65535", "192.168.10.11:1"} {
		peers[0].Endpoint = endpoint
		if err := CheckPeers(network, "hub", peers); err != nil {
			t.Fatal("legitimate operator roaming", err)
		}
	}
	for _, endpoint := range []string{"[::1]:51820", "[::ffff:198.51.100.40]:22", "example.org:5555", "192.0.2.1:0", "192.0.2.1:023"} {
		changed := slices.Clone(peers)
		changed[0].Endpoint = endpoint
		if CheckPeers(network, "hub", changed) == nil {
			t.Fatal("invalid learned endpoint", endpoint)
		}
	}
	for _, change := range []func([]PeerStatus){
		func(p []PeerStatus) { p[0].PersistentKeepaliveInterval = "25s" },
		func(p []PeerStatus) { p[0].PresharedKeyConfigured = true },
		func(p []PeerStatus) { p[0].AllowedIPs = []string{op.Address + "/32", spoke.Address + "/32"} },
		func(p []PeerStatus) { p[0].PublicKey = p[1].PublicKey },
		func(p []PeerStatus) { p[1].Endpoint = "203.0.113.7:1234" },
	} {
		changed := slices.Clone(peers)
		change(changed)
		if CheckPeers(network, "hub", changed) == nil {
			t.Fatal("accepted incorrect operator or worker")
		}
	}
	worker := PeerStatus{PublicKey: hub.PublicKey, AllowedIPs: []string{hub.Address + "/32"}, Endpoint: network.Endpoint, PersistentKeepaliveInterval: "25s"}
	if err := CheckPeers(network, "nat", []PeerStatus{worker}); err != nil {
		t.Fatal("operator should be absent on spokes", err)
	}
	if CheckPeers(network, "nat", []PeerStatus{worker, peers[0]}) == nil {
		t.Fatal("extra operator accepted on worker")
	}
	op.Source = spoke.Source
	if CheckPeers(network, "hub", peers) == nil {
		t.Fatal("operator with worker source accepted")
	}
}
