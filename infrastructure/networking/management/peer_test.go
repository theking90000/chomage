package management

import (
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"os"
	"os/exec"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/networking"
)

func TestRecoveryPeerAcrossProcesses(t *testing.T) {
	if peer := os.Getenv("CHOMAGE_TEST_BUSY_PEER"); peer != "" {
		if _, err := lockRecoveryPeer(peer); err != errPeerBusy {
			t.Fatal("second checkout did not see the busy peer", err)
		}
		if _, err := lockRecoveryPeer(os.Getenv("CHOMAGE_TEST_OTHER_PEER")); err != nil {
			t.Fatal("independent peer blocked", err)
		}
		// Exit without cleanup, as after a crash.
		return
	}

	peer, other := rand.Text(), rand.Text()
	release, err := lockRecoveryPeer(peer)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestRecoveryPeerAcrossProcesses$")
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), "CHOMAGE_TEST_BUSY_PEER="+peer, "CHOMAGE_TEST_OTHER_PEER="+other)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("child process failed, %v\n%s", err, out)
	}
	unlock, err := lockRecoveryPeer(other)
	if err != nil {
		t.Fatal("process exit left a stale lock", err)
	}
	unlock()
}

type testOperator []byte

func (k testOperator) OperatorKey(instance.Config) ([]byte, error)      { return bytes.Clone(k), nil }
func (testOperator) TalosTLS(instance.Config) (*tls.Config, error)      { return nil, errTransport }
func (testOperator) KubernetesTLS(instance.Config) (*tls.Config, error) { return nil, errTransport }

// Like watch relays, open one transport and select a gateway on each pass.
// The single gateway needs no readiness probe, so no client traffic is sent.
func TestRelayWatcherKeepsRecoveryPeerBetweenChecks(t *testing.T) {
	c, err := instance.Load("../../../tests/fixtures/offline/chomage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	c.GitOps = &coreapi.GitOps{Repository: "ssh://git@git.example.org/group/platform.git", Branch: "main"}
	key := make(testOperator, 32)
	rand.Read(key)
	public, err := networking.PublicKey(key)
	if err != nil {
		t.Fatal(err)
	}
	gateway, err := networking.PublicKey(bytes.Repeat([]byte{42}, 32))
	if err != nil {
		t.Fatal(err)
	}
	const endpoint = "192.0.2.10:51820"
	c.Tunnel = &networkplan.ResolvedNetwork{
		Name: "backbone", Subnet: "10.68.0.0/24", Hub: "beacon", Endpoint: endpoint,
		Operator: &networkplan.WireGuardPeer{Address: "10.68.0.254", PublicKey: public},
		Peers:    map[string]networkplan.WireGuardPeer{"beacon": {Address: "10.68.0.1", PublicKey: gateway}},
		Members:  networkplan.Topology{"10.68.0.1": {Machine: "beacon", Address: "10.68.0.1", Endpoint: endpoint}},
	}
	ctx, stop, err := Open(t.Context(), c, key)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	for range 2 {
		if gateway, err := Select(ctx, c, 50000); err != nil || gateway != "beacon" {
			t.Fatal("watcher lost its gateway", err)
		}
		if _, closeOther, err := Open(t.Context(), c, key); err != errPeerBusy {
			if closeOther != nil {
				closeOther()
			}
			t.Fatal("overlap did not report conflict", err)
		}
	}
	stop()
	_, closeNext, err := Open(t.Context(), c, key)
	if err != nil {
		t.Fatal("watcher left the recovery peer locked", err)
	}
	closeNext()
}
