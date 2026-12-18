package intent

import (
	"bytes"
	"crypto/ecdh"
	"encoding/base64"
	"maps"
	"reflect"
	"strings"
	"testing"
)

func testTunnelKey(t *testing.T, seed byte) string {
	t.Helper()
	k, e := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{seed}, 32))
	if e != nil {
		t.Fatal(e)
	}
	return base64.StdEncoding.EncodeToString(k.PublicKey().Bytes())
}

func TestTunnelIndependentOfMachineAddress(t *testing.T) {
	c := enrollment(t)
	ready := c.Cluster.Trust
	c.Cluster.Trust = Trust{}
	f, err := Split(c)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Encode(NewResource("Tunnel", "backbone", Tunnel{Hub: "beacon", Endpoint: "192.0.2.10:51820", Subnet: "10.68.0.0/24"}))
	if err != nil {
		t.Fatal(err)
	}
	f["sites/any.yaml"] = append(b, append([]byte("---\n"), f["machine-beacon.yaml"]...)...)
	delete(f, "machine-beacon.yaml")
	draft, err := f.Draft()
	if err != nil || draft.Tunnel == nil || draft.Tunnel.Name != "backbone" || draft.NodeAddress("beacon") != "" {
		t.Fatal("missing or implicit tunnel identity", err)
	}
	if !reflect.DeepEqual(draft.Machines, c.Machines) || c.NodeAddress("beacon") != "192.0.2.10" {
		t.Fatal("changed the direct transport")
	}
	draft.Tunnel.Endpoint = "203.0.113.32:51821"
	hub, err := draft.Tunnel.WithPeer("beacon", testTunnelKey(t, 1), "")
	if err != nil || draft.Tunnel.Peers != nil {
		t.Fatal("assigned before approval", err)
	}
	c.Tunnel = hub
	c.Cluster.Trust = ready
	if err := c.Validate(); err != nil || c.NodeAddress("beacon") != "10.68.0.1" || c.Machines["beacon"].Address != "192.0.2.10" {
		t.Fatal(err)
	}
	a := c.Machines["beacon"]
	a.Role = "worker"
	a.Hostname = "localvm"
	a.Address = "192.168.10.11"
	a.Identity.MAC = "02:00:00:00:00:11"
	a.Identity.UUID = "59e927e5-2450-46c9-8682-07af5d6e0fd9"
	c.Machines["localvm"] = a
	t2, err := hub.WithPeer("localvm", testTunnelKey(t, 2), "203.0.113.47")
	if err != nil || len(hub.Peers) != 1 || hub.Peers["beacon"] != t2.Peers["beacon"] {
		t.Fatal("existing lease moved", err)
	}
	c.Tunnel = t2
	if err := c.Validate(); err != nil || c.NodeAddress("localvm") != "10.68.0.2" || a.Address == c.NodeAddress("localvm") {
		t.Fatal(err)
	}
	round, err := Split(c)
	if err != nil {
		t.Fatal(err)
	}
	result, err := round.Compile()
	if err != nil || !reflect.DeepEqual(result, c) {
		t.Fatal("tunnel round trip", err)
	}
	for _, field := range []string{"endpoint", "subnet", "publicKey", "peers", "10.68.0"} {
		if strings.Contains(string(round["machine-localvm.yaml"]), field) {
			t.Fatal("tunnel field on Machine", field)
		}
	}
	for _, name := range []string{"beacon", "localvm", "else"} {
		if _, err := t2.WithPeer(name, testTunnelKey(t, 2), "203.0.113.47"); err == nil {
			t.Fatal("reused peer identity", name)
		}
	}
	t2.Subnet = "10.68.0.0/30"
	if _, err := t2.WithPeer("other", testTunnelKey(t, 3), "203.0.113.47"); err == nil {
		t.Fatal("allocated broadcast address")
	}
}

func TestWorkerCannotDialItself(t *testing.T) {
	c := enrollment(t)
	c.Cluster.Trust = Trust{}
	c.Tunnel = &Tunnel{Name: "backbone", Endpoint: "203.0.113.1:51820", Subnet: "10.68.0.0/24", Hub: "beacon"}
	c.Machines["worker"] = Machine{Role: "worker", Address: "203.0.113.1"}
	if err := c.validate(true); err == nil || !strings.Contains(err.Error(), "own address") {
		t.Fatal("self-loop should fail before discovery", err)
	}
	c.Tunnel.Endpoint = "192.0.2.10:51820"
	if err := c.validate(true); err != nil {
		t.Fatal(err)
	}
}

func TestTunnelInvalid(t *testing.T) {
	c := enrollment(t)
	base := Tunnel{Name: "backbone", Endpoint: "192.0.2.10:51820", Subnet: "10.68.0.0/24", Hub: "beacon"}
	hub, e := base.WithPeer("beacon", testTunnelKey(t, 1), "")
	if e != nil {
		t.Fatal(e)
	}
	c.Tunnel = hub
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	reject := func(t *testing.T, n Tunnel) {
		t.Helper()
		bad := c
		bad.Tunnel = &n
		if bad.Validate() == nil {
			t.Fatal("accepted invalid tunnel")
		}
	}
	for _, a := range []string{"localhost:51820", "192.0.2.10", "192.0.2.10:4789", "192.0.2.10:53", "192.0.2.10:68", "192.0.2.10:00001", "192.0.2.10:0", "100.65.0.1:51820", "192.168.10.1:51820", "[::1]:51820", "[2001:db8::1]:51820", "0.0.0.0:51820"} {
		t.Run(a, func(t *testing.T) { n := *hub; n.Endpoint = a; reject(t, n) })
	}
	for _, s := range []string{"10.68.0.1/24", "172.16.0.0/11", "172.16.0.0/31", "10.68.0.0/32", "0.0.0.0/0", "10.0.0.0/8", "10.244.0.0/16", "10.96.0.0/24", "192.0.2.0/24", "fd12::/64"} {
		t.Run(s, func(t *testing.T) {
			n := *hub
			n.Subnet = s
			if _, err := n.subnet(); err == nil {
				t.Fatal("accepted invalid range")
			}
		})
	}
	for _, ip := range []string{"", "10.68.0.0", "10.68.0.255", "10.69.0.1", "192.0.2.10"} {
		n := *hub
		n.Peers = maps.Clone(hub.Peers)
		n.Peers["beacon"] = TunnelPeer{Address: ip, PublicKey: testTunnelKey(t, 1)}
		reject(t, n)
	}
	for _, key := range []string{"", "?", base64.StdEncoding.EncodeToString(make([]byte, 32)), testTunnelKey(t, 1) + "\n"} {
		if _, err := base.WithPeer("beacon", key, ""); err == nil {
			t.Fatal("accepted invalid key")
		}
	}
	for _, edit := range []func(*Tunnel){
		func(n *Tunnel) { n.Hub = "gone" },
		func(n *Tunnel) { n.Peers = nil },
		func(n *Tunnel) { n.Peers = map[string]TunnelPeer{"a": hub.Peers["beacon"]} },
		func(n *Tunnel) {
			n.Peers = map[string]TunnelPeer{"beacon": {Address: "10.68.0.7", PublicKey: "invalid"}}
		},
	} {
		n := *hub
		edit(&n)
		reject(t, n)
	}
	f, err := Split(c)
	if err != nil {
		t.Fatal(err)
	}
	f["copy.yaml"] = bytes.Replace(f["tunnel.yaml"], []byte("backbone"), []byte("another"), 1)
	if _, e := f.Compile(); e == nil {
		t.Fatal("multiple tunnel declarations")
	}
	c.Cluster.Trust = Trust{}
	if _, err := Split(c); err != nil {
		t.Fatal("desired peer assignments do not require a live cluster", err)
	}
	if err := c.ValidateAccess(); err == nil {
		t.Fatal("public peer declarations alone cannot authenticate a client")
	}
	c.Tunnel = &base
	m := c.Machines["beacon"]
	m.Address = "10.68.0.33"
	c.Machines["beacon"] = m
	if _, err := Split(c); err == nil {
		t.Fatal("management and tunnel addresses overlap")
	}
	m.Address = "192.0.2.10"
	m.Provisioning.AdminIPv4 = "10.68.0.33/32"
	c.Machines["beacon"] = m
	if _, err := Split(c); err == nil {
		t.Fatal("operator and tunnel addresses overlap")
	}
}
