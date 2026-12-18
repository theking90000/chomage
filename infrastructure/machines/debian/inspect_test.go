package debian

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// Queue client writes so both peers can send their initial version strings
// before reading. The server uses synchronous writes, which guarantee its
// algorithm proposal reaches the client before an incompatible peer closes.
type bufferedPipe struct {
	net.Conn
	queue chan []byte
	done  chan struct{}
	once  sync.Once
}

func (c *bufferedPipe) Write(p []byte) (int, error) {
	select {
	case <-c.done:
		return 0, net.ErrClosed
	case c.queue <- bytes.Clone(p):
		return len(p), nil
	}
}

func (c *bufferedPipe) Close() error {
	c.once.Do(func() { close(c.done); c.Conn.Close() })
	return nil
}

func buffered(conn net.Conn) *bufferedPipe {
	c := &bufferedPipe{Conn: conn, queue: make(chan []byte, 16), done: make(chan struct{})}
	go func() {
		for {
			select {
			case <-c.done:
				return
			case b := <-c.queue:
				if _, err := conn.Write(b); err != nil {
					c.Close()
					return
				}
			}
		}
	}()
	return c
}

func socketPair(t *testing.T) (net.Conn, net.Conn) {
	t.Helper()
	a, b := net.Pipe()
	client, server := buffered(a), b
	t.Cleanup(func() { client.Close(); server.Close() })
	return client, server
}

func syntheticKey(t *testing.T) (ssh.Signer, []byte) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return signedMaterial(t, key)
}

func signedMaterial(t *testing.T, key any) (ssh.Signer, []byte) {
	t.Helper()
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(key, "synthetic")
	if err != nil {
		t.Fatal(err)
	}
	return signer, pem.EncodeToMemory(block)
}

func hostLine(key ssh.Signer) string {
	return strings.TrimSuffix(string(ssh.MarshalAuthorizedKey(key.PublicKey())), "\n")
}

type behavior struct {
	host           ssh.Signer
	authorized     ssh.PublicKey
	none           bool
	output, stderr []byte
	status         uint32
}

type event struct {
	user, command string
	input         []byte
}

func (b behavior) serve(raw net.Conn, done chan<- event) {
	var seen event
	defer func() { raw.Close(); done <- seen }()
	cfg := ssh.ServerConfig{
		NoClientAuth: b.none,
		PublicKeyCallback: func(c ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			seen.user = c.User()
			if !bytes.Equal(b.authorized.Marshal(), key.Marshal()) {
				return nil, errors.New("DO-NOT-PRINT")
			}
			return nil, nil
		},
	}
	cfg.AddHostKey(b.host)
	c, channels, requests, err := ssh.NewServerConn(raw, &cfg)
	if err != nil {
		return
	}
	defer c.Close()
	go ssh.DiscardRequests(requests)
	open, ok := <-channels
	if !ok || open.ChannelType() != "session" {
		return
	}
	ch, requests, err := open.Accept()
	if err != nil {
		return
	}
	req, ok := <-requests
	if !ok || req.Type != "exec" {
		return
	}
	var message struct{ Command string }
	if ssh.Unmarshal(req.Payload, &message) != nil {
		return
	}
	seen.command = message.Command
	if req.Reply(true, nil) != nil {
		return
	}
	seen.input, err = io.ReadAll(io.LimitReader(ch, int64(len(script)+1)))
	if err != nil {
		return
	}
	if len(b.stderr) > 0 {
		_, _ = ch.Stderr().Write(b.stderr)
	}
	_, _ = ch.Write(b.output)
	_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{b.status}))
	ch.Close()
	c.Wait()
}

func TestPinnedSSH(t *testing.T) {
	host, _ := syntheticKey(t)
	user, secret := syntheticKey(t)
	other, _ := syntheticKey(t)
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	rsaSigner, rsaSecret := signedMaterial(t, rsaKey)
	for _, tc := range []struct {
		name string
		want error
	}{
		{"inspect", nil}, {"discover", nil}, {"debian-sudo", nil}, {"different-host-key", ErrIdentity},
		{"rsa-user", nil}, {"other-host-algorithm", ErrIdentity},
		{"wrong-client-key", ErrAuthentication}, {"no-auth", ErrAuthentication},
		{"nonzero", ErrIncomplete}, {"stderr", ErrIncomplete}, {"oversized", ErrIncomplete},
		{"truncated", ErrIncomplete}, {"partial-pin", ErrIdentity},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pin := target()
			pin.HostKey = hostLine(host)
			wantAddress := "192.0.2.10:22"
			server := behavior{host: host, authorized: user.PublicKey(), output: envelope(sample(false))}
			private := secret
			full := true
			wantUser := "root"
			switch tc.name {
			case "debian-sudo":
				pin.User, wantUser = "debian", "debian"
			case "discover", "partial-pin":
				full = false
				pin = Target{Address: pin.Address, Port: 2222, HostKey: pin.HostKey}
				wantAddress = "192.0.2.10:2222"
				v := sample(false)
				v["ssh"] += "22"
				server.output = envelope(v)
				if tc.name == "partial-pin" {
					pin.Identity.UUID = table
				}
			case "different-host-key":
				pin.HostKey = hostLine(other)
			case "other-host-algorithm":
				server.host = rsaSigner
			case "rsa-user":
				private, server.authorized = rsaSecret, rsaSigner.PublicKey()
			case "wrong-client-key":
				server.authorized = other.PublicKey()
			case "no-auth":
				server.none = true
			case "nonzero":
				server.status = 1
			case "stderr":
				server.stderr = []byte("DO-NOT-PRINT")
			case "oversized":
				server.output = bytes.Repeat([]byte{'a'}, maxOutput+1)
			case "truncated":
				server.output = []byte("DO-NOT-PRINT")
			}
			client, peer := socketPair(t)
			done := make(chan event, 1)
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			if err := peer.SetDeadline(time.Now().Add(8 * time.Second)); err != nil {
				t.Fatal(err)
			}
			go server.serve(peer, done)
			dial := func(_ context.Context, address string) (net.Conn, error) {
				if address != wantAddress {
					t.Fatal("unexpected SSH destination")
				}
				return client, nil
			}
			f, err := inspect(ctx, pin, private, full, dial)
			if !errors.Is(err, tc.want) {
				t.Fatalf("expected %v, got %v", tc.want, err)
			}
			if err != nil && (!reflect.DeepEqual(f, Facts{}) || strings.Contains(err.Error(), "DO-NOT-PRINT")) {
				t.Fatal("exposed partial or sensitive data")
			}
			var got event
			select {
			case got = <-done:
			case <-ctx.Done():
				t.Fatal("SSH server did not stop")
			}
			switch tc.name {
			case "different-host-key", "other-host-algorithm":
				if got.user != "" || got.command != "" {
					t.Fatal("attempted authentication before checking the host key")
				}
			case "wrong-client-key", "no-auth":
				if got.command != "" {
					t.Fatal("ran a command without verified key authentication")
				}
			default:
				if got.user != wantUser || got.command != pin.command(inspectProgram) || !bytes.Equal(got.input, script) ||
					(wantUser == "debian") != strings.HasPrefix(got.command, "exec /usr/bin/sudo -n -- ") {
					t.Fatal("unexpected SSH user, remote command or input")
				}
				if err == nil && f.Identity != target().Identity {
					t.Fatal("incorrect observed hardware")
				}
			}
		})
	}
}

func TestInvalidPinsNeverDial(t *testing.T) {
	host, key := syntheticKey(t)
	original := target()
	original.HostKey = hostLine(host)
	deny := func(context.Context, string) (net.Conn, error) {
		t.Fatal("dialed despite invalid input")
		return nil, nil
	}
	for _, mutate := range []func(*Target){
		func(t *Target) { t.User = "untrusted" },
		func(t *Target) { t.Link = "lo" },
		func(t *Target) { t.Link = "siderolinktun" },
		func(t *Target) { t.Link = "eth0\n" },
		func(t *Target) { t.HostKey = "" },
		func(t *Target) { t.HostKey += " comment" },
		func(t *Target) { t.HostKey += "\n" },
		func(t *Target) { t.HostKey = "restrict " + t.HostKey },
		func(t *Target) { t.Address = "my-ssh-alias" },
		func(t *Target) { t.Address = "192.0.2.10; false" },
		func(t *Target) { t.Address = "::ffff:192.0.2.10" },
		func(t *Target) { t.Address = "fe80::1%eth0" },
		func(t *Target) { t.Identity.Disk = "/dev/vda1" },
		func(t *Target) { t.Identity.Bytes = 3 },
		func(t *Target) { t.Identity.MAC = "ff:ff:ff:ff:ff:ff" },
		func(t *Target) { t.Identity.UUID = "DO-NOT-PRINT" },
	} {
		pin := original
		mutate(&pin)
		if _, err := inspect(t.Context(), pin, key, false, deny); !errors.Is(err, ErrInvalidTarget) {
			t.Fatal(err)
		}
	}
	missingLink := original
	missingLink.Link = ""
	if _, err := inspect(t.Context(), missingLink, key, true, deny); !errors.Is(err, ErrInvalidTarget) {
		t.Fatal("full inspection accepted a missing link pin", err)
	}
	if _, err := Inspect(t.Context(), Target{Address: original.Address, HostKey: original.HostKey}, nil); !errors.Is(err, ErrInvalidTarget) {
		t.Fatal(err)
	}
	if _, err := Discover(t.Context(), Target{Address: original.Address}, nil); !errors.Is(err, ErrInvalidTarget) {
		t.Fatal(err)
	}
	if _, err := inspect(t.Context(), original, []byte("DO-NOT-PRINT"), true, deny); !errors.Is(err, ErrAuthentication) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := inspect(ctx, original, key, true, deny); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestConnectionErrors(t *testing.T) {
	host, key := syntheticKey(t)
	pin := target()
	pin.HostKey = hostLine(host)
	noRoute := func(context.Context, string) (net.Conn, error) { return nil, errors.New("DO-NOT-PRINT") }
	if _, err := inspect(t.Context(), pin, key, true, noRoute); !errors.Is(err, ErrUnreachable) || strings.Contains(err.Error(), "DO-NOT-PRINT") {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	client, peer := net.Pipe()
	defer peer.Close()
	handshake := func(context.Context, string) (net.Conn, error) {
		cancel()
		return client, nil
	}
	if _, err := inspect(ctx, pin, key, true, handshake); !errors.Is(err, context.Canceled) || !errors.Is(err, ErrIncomplete) {
		t.Fatal(err)
	}
}
