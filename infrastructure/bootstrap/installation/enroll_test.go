package installation

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"golang.org/x/crypto/ssh"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/machines/debian"
)

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func hostKey(t *testing.T) string {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	key, err := ssh.NewPublicKey(pub)
	must(t, err)
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
}

func offeredHost(t *testing.T, address string, port uint16, line string) hostProbe {
	t.Helper()
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
	must(t, err)
	return func(ctx context.Context, ip string, p uint16) (string, error) {
		if ip != address || p != port {
			t.Fatal("wrong SSH probe endpoint")
		}
		return ssh.FingerprintSHA256(key), ctx.Err()
	}
}

func machine(t *testing.T) coreapi.Machine {
	c, err := instance.Load("../../../tests/fixtures/offline/chomage.yaml")
	must(t, err)
	m := c.Machines["beacon"]
	m.Hostname = "beacon"
	m.Address = m.Provisioning.Address
	m.Provisioning = &coreapi.Provisioning{Address: m.Address, User: "debian", Port: 22, HostKey: hostKey(t), Link: "ens3", AdminIPv4: "198.51.100.40/32"}
	return m
}

func TestVerifyCandidate(t *testing.T) {
	key := hostKey(t)
	probe := offeredHost(t, "192.0.2.10", 2222, key)
	verify := func(context.Context, string, uint16, string) (string, error) { return key, nil }
	candidate := debian.Target{Address: "192.0.2.10", Port: 2222, User: "root"}
	target, err := verifyCandidate(t.Context(), probe, verify, candidate)
	must(t, err)
	if target.HostKey != key || target.User != "root" {
		t.Fatal("wrong guest")
	}
	target.HostKey = hostKey(t)
	if _, err = verifyCandidate(t.Context(), probe, verify, target); err == nil {
		t.Fatal("accepted a changed SSH key")
	}
}
