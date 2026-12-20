package intent

import (
	"maps"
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
		got, err := (ResolvedNetwork{Subnet: subnet}).OperatorAddress()
		if err != nil || got != want {
			t.Fatal("wrong last host", subnet, got, err)
		}
	}
	for _, invalid := range []string{"", "10.68.0.1/24", "10.68.0.0/31", "10.0.0.0/8", "192.0.2.0/24", "fd00::/64"} {
		if got, err := (ResolvedNetwork{Subnet: invalid}).OperatorAddress(); err == nil || got != "" {
			t.Fatal("operator allocated from invalid subnet", invalid)
		}
	}
}

func TestOperatorCapacityWithExplicitAddresses(t *testing.T) {
	c := enrollment(t)
	c.Tunnel = managementNetwork(t)
	c.Tunnel.Subnet = "10.68.0.0/30"
	c.Tunnel.Operator.Address = "10.68.0.2"
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	c.Machines["west"] = Machine{Role: "worker", Address: "192.168.10.11"}
	if c.ValidateCredentials() == nil {
		t.Fatal("queued worker overcommitted management network")
	}
}

func TestRecoveryPeerIsSeparate(t *testing.T) {
	c := waitingWorkers(t)
	op := *c.Tunnel.Operator
	if c.NodeAddress("operator") != "" || len(c.Enrolled().Machines) != 1 || len(c.Tunnel.Peers) != 1 {
		t.Fatal("operator became a machine")
	}
	reused := c.Tunnel.WithPreparedPeer("west", WireGuardPeer{Address: "10.68.0.2", PublicKey: op.PublicKey})
	if reused.validate(c, true) == nil {
		t.Fatal("worker reused the operator key")
	}
	for _, bad := range []WireGuardPeer{
		{}, {Address: op.Address, PublicKey: "invalid"}, {Address: op.Address, PublicKey: c.Tunnel.Peers["beacon"].PublicKey},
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
