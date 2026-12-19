package reconcile

import (
	"bytes"
	"crypto/ed25519"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/networking"
)

func TestMemberComparisonSkipsOnlyFluxAndRequiresExactHubPeerCount(t *testing.T) {
	c, s := sample(t)
	c.GitOps = &intent.GitOps{Repository: "ssh://git@git.example.org/group/platform.git", Branch: "main", SyncNamespace: "sync", WorkloadNamespace: "apps"}
	hubKey, err := networking.PublicKey(bytes.Repeat([]byte{0x42}, 32))
	if err != nil {
		t.Fatal(err)
	}
	network := intent.Tunnel{Name: "backbone", Endpoint: "203.0.113.8:51920", Subnet: "10.68.0.0/24", Hub: "beacon"}
	network.Peers = map[string]intent.TunnelPeer{"beacon": {Address: "10.68.0.1", PublicKey: hubKey}}
	c.Tunnel = &network
	observed := s.Machines["beacon"]
	observed.Tunnel = &TunnelEvidence{PublicKey: hubKey, Address: "10.68.0.1", InternalIP: "10.68.0.1", ListenPort: 51920}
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
	worker.Provisioning = &intent.Provisioning{User: "debian", HostKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(host))), Link: "ens3", AdminIPv4: "198.51.100.40/32"}
	c.Machines["west"] = worker
	key, err := networking.PublicKey(bytes.Repeat([]byte{0x61}, 32))
	if err != nil {
		t.Fatal(err)
	}
	c.Tunnel.Peers["west"] = intent.TunnelPeer{Address: "10.68.0.2", PublicKey: key, Source: "203.0.113.11"}
	c.Cluster.Trust.Joining, c.Cluster.Trust.Pending = "west", intent.Prepared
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
	observed.Tunnel.PeerCount = 1
	if !updated.Compare(s).Converged() || previous.Compare(s).Converged() {
		t.Fatal("approved additional peer was not required")
	}
	s.HealthyVoters = 0
	if updated.Compare(s).Converged() {
		t.Fatal("lost health checks")
	}
}
