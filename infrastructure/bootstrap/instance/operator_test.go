package instance

import (
	"maps"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/plan"
)

func TestOperatorCapacityWithExplicitAddresses(t *testing.T) {
	c := enrollment(t)
	c.Tunnel = managementNetwork(t)
	c.Tunnel.Subnet = "10.68.0.0/30"
	c.Tunnel.Operator.Address = "10.68.0.2"
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	c.Machines["west"] = coreapi.Machine{Role: "worker", Address: "192.168.10.11"}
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
	reused := c.Tunnel.WithPreparedPeer("west", networkplan.WireGuardPeer{Address: "10.68.0.2", PublicKey: op.PublicKey})
	if reused.Validate(c.Machines, c.GitOps != nil, true) == nil {
		t.Fatal("worker reused the operator key")
	}
	for _, bad := range []networkplan.WireGuardPeer{
		{}, {Address: op.Address, PublicKey: "invalid"}, {Address: op.Address, PublicKey: c.Tunnel.Peers["beacon"].PublicKey},
		{Address: "10.68.0.1", PublicKey: op.PublicKey}, {Address: "10.68.0.25", PublicKey: op.PublicKey},
	} {
		n := *c.Tunnel
		n.Operator = &bad
		if n.Validate(c.Machines, c.GitOps != nil, true) == nil {
			t.Fatal("accepted invalid operator assignment")
		}
	}
	n := *c.Tunnel
	n.Peers = maps.Clone(n.Peers)
	peer := n.Peers["beacon"]
	peer.Address = op.Address
	n.Peers["beacon"] = peer
	if n.Validate(c.Machines, c.GitOps != nil, true) == nil {
		t.Fatal("hub reused operator address")
	}
}
