package linuxhost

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
			target := machine.SSH{User: "cloud-user", Address: "127.0.0.1", Port: uint16(listener.Addr().(*net.TCPAddr).Port), HostKey: tc.declared}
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

func TestLinuxKexecEligibility(t *testing.T) {
	// No distribution, hypervisor or legacy kexec tool is needed.
	for _, arch := range []string{"x86_64", "aarch64"} {
		t.Run(arch, func(t *testing.T) {
			f := Facts{
				RootPartition: "/dev/sda1", PartitionTable: "dos",
				Partitions: []Partition{{Path: "/dev/sda1", Type: "0x83", Mountpoints: []string{"/"}}},
				Link: Link{Name: "eth0", Address: "192.0.2.2", PrefixLength: 24, MTU: 1500, Gateway: "192.0.2.1",
					Routes: []Route{{Destination: "0.0.0.0/0", Gateway: "192.0.2.1"}}},
			}
			v := sections{
				"arch": arch, "firmware": "non-efi", "boot": "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa",
				"uuid":     "/sys/firmware/devicetree/base/system-uuid 00112233445566778899aabbccddeeff",
				"fileload": "CONFIG_KEXEC_FILE=y", "loaded": "0", "disabled": "0",
				"guard": "clear", "idle": "1", "lockdown": "[none] integrity confidentiality",
			}
			if err := f.platform(v); err != nil {
				t.Fatal(err)
			}
			baseline := f
			if !f.kernel(v) {
				t.Fatal("incomplete kexec observation")
			}
			if err := f.Eligible(); err != nil {
				t.Fatal(err)
			}
			for key, bad := range map[string]string{
				"fileload": "# CONFIG_KEXEC_FILE is not set", "disabled": "1", "loaded": "1",
				"guard": "1:23", "idle": "0", "lockdown": "none [integrity] confidentiality",
			} {
				prev := v[key]
				v[key] = bad
				next := baseline
				if !next.kernel(v) {
					t.Fatalf("failed to read %s", key)
				}
				if next.Eligible() == nil {
					t.Errorf("accepted unsafe %s", key)
				}
				v[key] = prev
			}
		})
	}
}

func TestSSHPrivilege(t *testing.T) {
	for _, user := range []string{"root", "admin", "cloud-user"} {
		g := Guest{target: machine.SSH{User: user}}
		cmd := g.command(inspectProgram)
		if strings.Contains(cmd, "sudo -n --") != (user != "root") || strings.Contains(cmd, user) {
			t.Errorf("unexpected command for %q: %s", user, cmd)
		}
	}
}
