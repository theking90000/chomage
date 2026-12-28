package debian

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"net"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/theking90000/chomage/packages/machine"
)

func TestProvisioningHostKey(t *testing.T) {
	newKey := func() (ssh.Signer, ed25519.PrivateKey) {
		t.Helper()
		_, k, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		s, err := ssh.NewSignerFromKey(k)
		if err != nil {
			t.Fatal(err)
		}
		return s, k
	}
	first, _ := newKey()
	other, _ := newKey()
	_, client := newKey()
	block, err := ssh.MarshalPrivateKey(client, "")
	if err != nil {
		t.Fatal(err)
	}
	pin := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(first.PublicKey())))
	for _, tc := range []struct {
		name, declared string
		servers        []ssh.Signer
		accept         bool
	}{
		{"first use", "", []ssh.Signer{first, first}, true},
		{"changed after probe", "", []ssh.Signer{first, other}, false},
		{"declared", pin, []ssh.Signer{first}, true},
		{"mismatch", pin, []ssh.Signer{other}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			listener, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			done := make(chan struct{})
			go func() {
				defer close(done)
				for i, server := range tc.servers {
					conn, err := listener.Accept()
					if err != nil {
						return
					}
					allowed := tc.accept && i == len(tc.servers)-1
					cfg := ssh.ServerConfig{PublicKeyCallback: func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) {
						if !allowed {
							t.Error("client attempted authentication before verifying the server")
						}
						return nil, nil
					}}
					cfg.AddHostKey(server)
					c, _, _, _ := ssh.NewServerConn(conn, &cfg)
					if c != nil {
						c.Close()
					}
					conn.Close()
				}
			}()
			target := machine.SSH{Address: "127.0.0.1", Port: uint16(listener.Addr().(*net.TCPAddr).Port), HostKey: tc.declared}
			guest, err := Open(ctx, target, pem.EncodeToMemory(block))
			if guest != nil {
				defer guest.Close()
				if guest.target.HostKey != pin {
					t.Error("inspection lost the verified host key")
				}
			}
			if (err == nil) != tc.accept {
				t.Fatalf("expected acceptance %v, got %v", tc.accept, err)
			}
			select {
			case <-done:
			case <-ctx.Done():
				t.Fatal("unexpected SSH handshake count")
			}
		})
	}
}
