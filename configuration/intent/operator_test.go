package intent

import (
	"bytes"
	"maps"
	"reflect"
	"testing"
)

func TestOperatorAddress(t *testing.T) {
	for subnet, want := range map[string]string{
		"192.168.10.8/30":  "192.168.10.10",
		"192.168.7.248/29": "192.168.7.254",
		"10.68.0.0/23":     "10.68.1.254",
		"10.0.0.0/10":      "10.63.255.254",
		"172.16.0.0/12":    "172.31.255.254",
	} {
		got, err := (Tunnel{Subnet: subnet}).OperatorAddress()
		if err != nil || got != want {
			t.Fatal("wrong last host", subnet, got, err)
		}
	}
	for _, invalid := range []string{"", "10.68.0.1/24", "10.68.0.0/31", "10.0.0.0/8", "192.0.2.0/24", "fd00::/64"} {
		if got, err := (Tunnel{Subnet: invalid}).OperatorAddress(); err == nil || got != "" {
			t.Fatal("operator allocated from invalid subnet", invalid)
		}
	}
}

func TestOperatorCapacityAndLegacyLeases(t *testing.T) {
	c := enrollment(t)
	trust := c.Cluster.Trust
	c.Cluster.Trust = Trust{}
	n := Tunnel{Name: "backbone", Hub: "beacon", Endpoint: "192.0.2.10:51820", Subnet: "10.68.0.0/30"}
	c.Tunnel = &n
	if _, err := Split(c); err != nil {
		t.Fatal(err)
	}
	worker := Machine{Role: "worker", Address: "192.168.10.11"}
	c.Machines["west"] = worker
	if _, err := Split(c); err == nil {
		t.Fatal("new /30 Tunnel had no room for an operator")
	}
	delete(c.Machines, "west")
	op := TunnelPeer{Address: "10.68.0.2", PublicKey: testTunnelKey(t, 3)}
	n.Operator = &op
	if _, err := Split(c); err == nil {
		t.Fatal("preseeded operator")
	}
	if _, err := n.WithPeer("beacon", testTunnelKey(t, 1), ""); err == nil {
		t.Fatal("enrolled hub with an unverified operator")
	}
	n.Operator = nil
	hub, err := n.WithPeer("beacon", testTunnelKey(t, 1), "")
	if err != nil {
		t.Fatal(err)
	}
	c.Cluster.Trust, c.Tunnel = trust, hub
	hub.Operator = &op
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if _, err := hub.NextAddress(); err == nil {
		t.Fatal("offered the reserved address")
	}
	if _, err := hub.WithPeer("west", testTunnelKey(t, 2), "203.0.113.12"); err == nil {
		t.Fatal("allocated the reserved address")
	}
	c.Machines["west"] = worker
	if c.ValidateCredentials() == nil {
		t.Fatal("queued worker overcommitted enrolled Tunnel")
	}
	hub.Operator = nil
	if err := c.ValidateCredentials(); err != nil {
		t.Fatal("legacy /30 lost its second machine slot", err)
	}
	next, err := hub.WithPeer("west", testTunnelKey(t, 2), "203.0.113.12")
	if err != nil || next.Operator != nil || next.Peers["west"].Address != op.Address {
		t.Fatal("legacy allocation changed", err)
	}
}

func TestTunnelOperatorIsSeparateAndStable(t *testing.T) {
	c := waitingWorkers(t)
	op := TunnelPeer{Address: "10.68.0.254", PublicKey: testTunnelKey(t, 3)}
	c.Tunnel.Operator = &op
	docs, err := Split(c)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := docs.Draft()
	if err != nil || !reflect.DeepEqual(c, parsed) || parsed.NodeAddress("operator") != "" ||
		len(parsed.Enrolled().Machines) != 1 || len(parsed.Tunnel.Peers) != 1 {
		t.Fatal("operator became a machine or broke the resource round trip", err)
	}
	if !bytes.Contains(docs["tunnel.yaml"], []byte("operator:")) || bytes.Contains(docs["machine-beacon.yaml"], []byte(op.PublicKey)) {
		t.Fatal("operator declared in wrong resource")
	}
	if _, err := c.Tunnel.WithPeer("west", op.PublicKey, "203.0.113.12"); err == nil {
		t.Fatal("worker reused the operator key")
	}
	next, err := c.Tunnel.WithPeer("west", testTunnelKey(t, 2), "203.0.113.12")
	if err != nil || next.Operator == nil || *next.Operator != op || next.Operator == c.Tunnel.Operator ||
		next.Peers["west"].Address != "10.68.0.2" || next.Peers["west"].Source != "203.0.113.12" {
		t.Fatal("worker enrollment changed operator or source handling", err)
	}
	for _, bad := range []TunnelPeer{
		{}, {Address: op.Address, PublicKey: "invalid"}, {Address: op.Address, PublicKey: c.Tunnel.Peers["beacon"].PublicKey},
		{Address: op.Address, PublicKey: op.PublicKey, Source: "203.0.113.12"},
		{Address: "10.68.0.1", PublicKey: op.PublicKey}, {Address: "10.68.0.25", PublicKey: op.PublicKey},
	} {
		n := *c.Tunnel
		n.Operator = &bad
		if n.validate(c, true) == nil {
			t.Fatal("accepted invalid operator assignment")
		}
	}
	n := *c.Tunnel
	n.Peers = maps.Clone(n.Peers)
	peer := n.Peers["beacon"]
	peer.Address = op.Address
	n.Peers["beacon"] = peer
	if n.validate(c, true) == nil {
		t.Fatal("hub reused operator address")
	}
}
