package reconcile

import (
	"bytes"
	"crypto/ed25519"
	"golang.org/x/crypto/ssh"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/networking"
)

func TestMemberComparisonSkipsOnlyFluxAndRequiresExactHubPeerCount(t *testing.T) {
	c, s := sample(t)
	c.GitOps = &coreapi.GitOps{Repository: "ssh://git@git.example.org/group/platform.git", Branch: "main"}
	hubKey, err := networking.PublicKey(bytes.Repeat([]byte{0x42}, 32))
	if err != nil {
		t.Fatal(err)
	}
	network := networkplan.ResolvedNetwork{Name: "backbone", Endpoint: "203.0.113.8:51920", Subnet: "10.68.0.0/24", Hub: "beacon"}
	network.Peers = map[string]networkplan.WireGuardPeer{"beacon": {Address: "10.68.0.1", PublicKey: hubKey}}
	op, err := networking.PublicKey(bytes.Repeat([]byte{0x73}, 32))
	if err != nil {
		t.Fatal(err)
	}
	network.Operator = &networkplan.WireGuardPeer{Address: "10.68.0.254", PublicKey: op}
	network.Members = networkplan.Topology{
		"10.68.0.1": {Address: "10.68.0.1", Machine: "beacon", Endpoint: network.Endpoint},
		"10.68.0.2": {Address: "10.68.0.2", Machine: "west"},
	}
	c.Tunnel = &network
	observed := s.Machines["beacon"]
	observed.Tunnel = &TunnelEvidence{PublicKey: hubKey, Address: "10.68.0.1", InternalIP: "10.68.0.1", ListenPort: 51920, PeerCount: 1, OperatorKey: op, OperatorAddress: network.Operator.Address}
	s.Machines["beacon"] = observed
	s.Flux = Flux{}
	current, err := NewMembers(c, nil)
	if err != nil || !current.Compare(s).Converged() || Compare(c, s).Converged() {
		t.Fatal("membership and ordinary Flux requirements differ", err)
	}
	worker := c.Machines["beacon"]
	worker.Role, worker.Hostname, worker.Address = "worker", "west", "192.0.2.11"
	worker.Identity.UUID, worker.Identity.MAC = "59e927e5-2450-46c9-8682-07af5d6e0fd9", "02:00:00:00:00:11"
	host, err := ssh.NewPublicKey(ed25519.NewKeyFromSeed(bytes.Repeat([]byte{1}, 32)).Public())
	if err != nil {
		t.Fatal(err)
	}
	worker.Provisioning = &coreapi.Provisioning{Address: worker.Address, User: "debian", HostKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(host))), Link: "ens3", AdminIPv4: "198.51.100.40/32"}
	c.Machines["west"] = worker
	key, err := networking.PublicKey(bytes.Repeat([]byte{0x61}, 32))
	if err != nil {
		t.Fatal(err)
	}
	c.Tunnel.Peers["west"] = networkplan.WireGuardPeer{Address: "10.68.0.2", PublicKey: key}
	c.Cluster.Trust.Joining, c.Cluster.Trust.Pending = "west", instance.Prepared
	selected := map[string]bool{"beacon": true}
	updated, err := NewMembers(c, selected)
	if err != nil {
		t.Fatal(err)
	}
	selected["beacon"] = false
	previous := updated.Previous("beacon")
	if len(updated.Current().Machines) != 1 || updated.Compare(s).Converged() || !previous.Compare(s).Converged() {
		t.Fatal("selection changed or old membership accepted")
	}
	observed.Tunnel.PeerCount = 2
	if !updated.Compare(s).Converged() || previous.Compare(s).Converged() {
		t.Fatal("approved additional peer was not required")
	}
	s.HealthyVoters = 0
	if updated.Compare(s).Converged() {
		t.Fatal("lost health checks")
	}
}
