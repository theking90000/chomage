package intent

import (
	"bytes"
	"crypto/ecdh"
	"encoding/base64"
	"maps"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/networking/api"
)

func testTunnelKey(t *testing.T, seed byte) string {
	t.Helper()
	k, e := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{seed}, 32))
	if e != nil {
		t.Fatal(e)
	}
	return base64.StdEncoding.EncodeToString(k.PublicKey().Bytes())
}

func managementNetwork(t *testing.T) *ResolvedNetwork {
	t.Helper()
	return &ResolvedNetwork{
		Name: "backbone", Hub: "beacon", Endpoint: "192.0.2.10:51820", Subnet: "10.68.0.0/24",
		Members: Topology{
			"10.68.0.1": {Address: "10.68.0.1", Machine: "beacon", Endpoint: "192.0.2.10:51820", Relay: true},
			"10.68.0.2": {Address: "10.68.0.2", Machine: "west"},
		},
		Peers:    map[string]WireGuardPeer{"beacon": {Address: "10.68.0.1", PublicKey: testTunnelKey(t, 1)}},
		Operator: &WireGuardPeer{Address: "10.68.0.254", PublicKey: testTunnelKey(t, 3)},
	}
}

func TestResolvedNetworkIsRuntimeOnly(t *testing.T) {
	c := enrollment(t)
	c.Tunnel = managementNetwork(t)
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if c.NodeAddress("beacon") != "10.68.0.1" || c.Machines["beacon"].Provisioning.Address != "192.0.2.10" {
		t.Fatal("management and SSH addresses must remain distinct")
	}
	if _, err := Split(c); err == nil {
		t.Fatal("serialized a resolved network")
	}
}

func TestWorkerCannotDialItself(t *testing.T) {
	c := enrollment(t)
	c.Cluster.Trust = Trust{}
	c.Tunnel = managementNetwork(t)
	c.Machines["worker"] = Machine{Role: "worker", Address: "192.0.2.10"}
	hub := c.Machines["beacon"]
	hub.Address = "203.0.113.1"
	c.Machines["beacon"] = hub
	if err := c.validate(true); err == nil || !strings.Contains(err.Error(), "own address") {
		t.Fatal("self-loop should fail before discovery", err)
	}
	c.Machines["worker"] = Machine{Role: "worker", Address: "192.168.10.11"}
	if err := c.validate(true); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidManagementNetwork(t *testing.T) {
	c := enrollment(t)
	hub := managementNetwork(t)
	c.Tunnel = hub
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	reject := func(t *testing.T, n ResolvedNetwork) {
		t.Helper()
		bad := c
		bad.Tunnel = &n
		if bad.Validate() == nil {
			t.Fatal("accepted invalid tunnel")
		}
	}
	for _, a := range []string{"localhost:51820", "192.0.2.10", "192.0.2.10:4789", "192.0.2.10:53", "192.0.2.10:68", "192.0.2.10:00001", "192.0.2.10:0", "100.65.0.1:51820", "192.168.10.1:51820", "[::1]:51820", "[2001:db8::1]:51820", "0.0.0.0:51820"} {
		t.Run(a, func(t *testing.T) {
			n := managementNetwork(t)
			n.Endpoint = a
			n.Members["10.68.0.1"] = networkingapi.NetworkMember{Address: "10.68.0.1", Endpoint: a}
			reject(t, *n)
		})
	}
	for _, s := range []string{"10.68.0.1/24", "172.16.0.0/11", "172.16.0.0/31", "10.68.0.0/32", "0.0.0.0/0", "10.0.0.0/8", "10.244.0.0/16", "10.96.0.0/24", "192.0.2.0/24", "fd12::/64"} {
		t.Run(s, func(t *testing.T) {
			if _, err := parseSubnet(s); err == nil {
				t.Fatal("accepted invalid range")
			}
		})
	}
	for _, ip := range []string{"", "10.68.0.0", "10.68.0.255", "10.69.0.1", "192.0.2.10"} {
		n := *hub
		n.Peers = maps.Clone(hub.Peers)
		n.Peers["beacon"] = WireGuardPeer{Address: ip, PublicKey: testTunnelKey(t, 1)}
		reject(t, n)
	}
	for _, key := range []string{"", "?", base64.StdEncoding.EncodeToString(make([]byte, 32)), testTunnelKey(t, 1) + "\n"} {
		if TunnelKey(key) {
			t.Fatal("accepted invalid key")
		}
	}
	for _, edit := range []func(*ResolvedNetwork){
		func(n *ResolvedNetwork) { n.Hub = "gone" },
		func(n *ResolvedNetwork) { n.Members = nil },
		func(n *ResolvedNetwork) { n.Operator = nil },
		func(n *ResolvedNetwork) { n.Peers = nil },
		func(n *ResolvedNetwork) { n.Peers = map[string]WireGuardPeer{"a": hub.Peers["beacon"]} },
		func(n *ResolvedNetwork) {
			n.Peers = map[string]WireGuardPeer{"beacon": {Address: "10.68.0.7", PublicKey: "invalid"}}
		},
	} {
		n := *hub
		edit(&n)
		reject(t, n)
	}
	c.Cluster.Trust = Trust{}
	if err := c.ValidateAccess(); err == nil {
		t.Fatal("public peer declarations alone cannot authenticate a client")
	}
	m := c.Machines["beacon"]
	m.Address = "10.68.0.33"
	c.Machines["beacon"] = m
	if err := c.validate(true); err == nil {
		t.Fatal("management and tunnel addresses overlap")
	}
	m.Address = "192.0.2.10"
	m.Provisioning.AdminIPv4 = "10.68.0.33/32"
	c.Machines["beacon"] = m
	if err := c.validate(true); err == nil {
		t.Fatal("operator and tunnel addresses overlap")
	}
}
