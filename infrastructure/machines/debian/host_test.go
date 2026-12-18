package debian

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/theking90000/chomage/infrastructure/bootstrap/artifacts"
	"golang.org/x/crypto/ssh"
)

// Accept even the anonymous "none" method so an accidental authentication
// cannot go unnoticed. Each call creates exactly one in-memory connection.
func keyExchangeDial(t *testing.T, server ssh.Signer, port uint16) dialFunc {
	t.Helper()
	called := false
	t.Cleanup(func() {
		if !called {
			t.Error("missing SSH handshake")
		}
	})
	return func(_ context.Context, addr string) (net.Conn, error) {
		want := "192.0.2.10:22"
		if port == 2222 {
			want = "192.0.2.10:2222"
		}
		if called || addr != want {
			t.Fatal("unexpected SSH target or retry")
		}
		called = true
		a, b := socketPair(t)
		if err := b.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
			t.Fatal(err)
		}
		done := make(chan bool, 1)
		go func() {
			auth := false
			cfg := ssh.ServerConfig{
				NoClientAuth:         true,
				NoClientAuthCallback: func(ssh.ConnMetadata) (*ssh.Permissions, error) { auth = true; return nil, nil },
				AuthLogCallback:      func(ssh.ConnMetadata, string, error) { auth = true },
			}
			cfg.AddHostKey(server)
			c, _, _, _ := ssh.NewServerConn(b, &cfg)
			if c != nil {
				auth = true
				c.Close()
			}
			b.Close()
			done <- auth
		}()
		t.Cleanup(func() {
			select {
			case attempted := <-done:
				if attempted {
					t.Fatal("authentication attempted during host-key verification")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("in-memory SSH server did not stop")
			}
		})
		return a, nil
	}
}

// Advertise one public key while signing the exchange with another.
type falseHostKey struct {
	ssh.Signer
	claim ssh.PublicKey
}

func (s falseHostKey) PublicKey() ssh.PublicKey { return s.claim }

func TestHostFingerprintRequiresFreshVerification(t *testing.T) {
	host, _ := syntheticKey(t)
	replacement, _ := syntheticKey(t)
	const address = "192.0.2.10"
	ctx := t.Context()
	for _, port := range []uint16{0, 2222} {
		pin, err := probeFingerprint(ctx, address, port, keyExchangeDial(t, host, port))
		if err != nil || pin != ssh.FingerprintSHA256(host.PublicKey()) {
			t.Fatal("expected only the canonical Ed25519 fingerprint", err)
		}
		line, err := verifyHost(ctx, address, port, pin, keyExchangeDial(t, replacement, port))
		if line != "" || !errors.Is(err, ErrIdentity) {
			t.Fatal("a replacement host inherited the fingerprint", err)
		}
		line, err = verifyHost(ctx, address, port, pin, keyExchangeDial(t, host, port))
		if line != hostLine(host) || err != nil {
			t.Fatal("fresh signed exchange failed", err)
		}
	}
	impostor := falseHostKey{Signer: replacement, claim: host.PublicKey()}
	if got, err := probeFingerprint(ctx, address, 0, keyExchangeDial(t, impostor, 0)); got != "" || !errors.Is(err, ErrIncomplete) {
		t.Fatal("unsigned identity exposed by probe", err)
	}
}

func TestVerifyHostStopsAtKeyExchange(t *testing.T) {
	host, _ := syntheticKey(t)
	other, _ := syntheticKey(t)
	pin := ssh.FingerprintSHA256(host.PublicKey())
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	wrongType, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := probeFingerprint(t.Context(), "192.0.2.10", 0, keyExchangeDial(t, wrongType, 0)); got != "" || !errors.Is(err, ErrIdentity) {
		t.Fatal("unsupported host key accepted by probe", err)
	}
	for _, tc := range []struct {
		name   string
		server ssh.Signer
		pin    string
		port   uint16
		want   error
	}{
		{"verified", host, pin, 0, nil},
		{"bare digest", host, strings.TrimPrefix(pin, "SHA256:"), 0, nil},
		{"keygen", host, "256 " + pin + " root@host.example (ED25519)", 2222, nil},
		{"keygen without label", host, "256\t" + pin + " root@debian-1", 0, nil},
		{"keygen user", host, "256 " + pin + " debian@host (ED25519)", 0, nil},
		{"keygen omitted comment", host, "256 " + pin + " (ED25519)", 0, nil},
		{"keygen no comment", host, "256 " + pin + " no comment (ED25519)", 0, nil},
		{"mismatch", host, ssh.FingerprintSHA256(other.PublicKey()), 0, ErrIdentity},
		{"keygen mismatch", host, "256 " + ssh.FingerprintSHA256(other.PublicKey()) + " root@host (ED25519)", 0, ErrIdentity},
		{"wrong-algorithm", wrongType, ssh.FingerprintSHA256(wrongType.PublicKey()), 0, ErrIdentity},
		{"wrong-signature", falseHostKey{Signer: other, claim: host.PublicKey()}, pin, 0, ErrIncomplete},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			line, err := verifyHost(ctx, "192.0.2.10", tc.port, tc.pin, keyExchangeDial(t, tc.server, tc.port))
			if !errors.Is(err, tc.want) || tc.want == nil && line != hostLine(host) || tc.want != nil && line != "" {
				t.Fatalf("unexpected key lookup result, want %v, got %v", tc.want, err)
			}
		})
	}
}

func TestVerifyHostFailClosed(t *testing.T) {
	host, _ := syntheticKey(t)
	pin := ssh.FingerprintSHA256(host.PublicKey())
	addr := "192.0.2.10"
	deny := func(context.Context, string) (net.Conn, error) {
		t.Fatal("invalid request reached the network")
		return nil, nil
	}
	bare := strings.TrimPrefix(pin, "SHA256:")
	report := "256 " + pin + " root@host"
	for _, invalid := range []string{"", pin + "=", pin + "\n", pin + " comment", " " + pin, strings.ToLower(pin),
		"SHA256:" + strings.Repeat("A", 42) + "B", "SHA256:" + strings.Repeat("x", 20), hostLine(host),
		bare + "=", "SHA256:" + pin, "MD5:" + bare, strings.Repeat("A", 42) + "B", "256 " + bare + " root@host",
		"4096 " + pin + " root@host", "256 " + pin, report + " (RSA)", report + " (ECDSA)", report + " (ed25519)",
		"256 " + pin + " debian@host", "256 " + pin + " no comment", "256 " + pin + " arbitrary text (ED25519)",
		"256 " + pin + " no comment (RSA)", "256 " + pin + " (ECDSA)", "256 " + pin + " debian@host (ED25519) " + pin,
		"256 " + pin + " debian@host (RSA)", "256 " + pin + " root@host " + pin + " (ED25519)",
		"256 " + pin + " unknown", "256 " + pin + " root@", "256 " + pin + " root@host;command", report + " arbitrary",
		"Fingerprint " + pin, pin + " " + pin, report + " " + pin, report + "\n" + report, "256\n" + pin + " root@host",
		report + " (ED25519) " + bare, report + "\r", report + "\x00", report + strings.Repeat("x", 512)} {
		if line, err := verifyHost(t.Context(), addr, 0, invalid, deny); line != "" || err != ErrHostFingerprint || !errors.Is(err, ErrInvalidTarget) {
			t.Fatal("invalid fingerprint accepted", err)
		}
	}
	for _, invalid := range []string{"", "host", "127.0.0.1", "192.0.2.010", "192.0.2.10:22", "0.0.0.0", "fe80::1%eth0", "2001:db8::1", "::ffff:192.0.2.10"} {
		if got, err := probeFingerprint(t.Context(), invalid, 0, deny); got != "" || !errors.Is(err, ErrInvalidTarget) {
			t.Fatal("invalid address reached probe", err)
		}
		if line, err := verifyHost(t.Context(), invalid, 0, pin, deny); line != "" || !errors.Is(err, ErrInvalidTarget) {
			t.Fatal("invalid address accepted", err)
		}
	}
	unreachable := func(context.Context, string) (net.Conn, error) { return nil, errors.New("UNPRINTABLE") }
	if got, err := probeFingerprint(t.Context(), addr, 0, unreachable); got != "" || !errors.Is(err, ErrUnreachable) || strings.Contains(err.Error(), "UNPRINTABLE") {
		t.Fatal("probe dial failure")
	}
	if line, err := verifyHost(t.Context(), addr, 0, pin, unreachable); line != "" || !errors.Is(err, ErrUnreachable) || strings.Contains(err.Error(), "UNPRINTABLE") {
		t.Fatal("bad dial failure")
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := HostFingerprint(canceled, addr, 0); got != "" || !errors.Is(err, context.Canceled) {
		t.Fatal("probe ignored cancellation")
	}
	if line, err := verifyHost(canceled, addr, 0, pin, deny); line != "" || !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancellation")
	}
	a, b := socketPair(t)
	b.Close()
	closed := func(context.Context, string) (net.Conn, error) { return a, nil }
	if line, err := verifyHost(t.Context(), addr, 0, pin, closed); line != "" || !errors.Is(err, ErrIncomplete) {
		t.Fatal("unexpected truncated handshake result", err)
	}
}

func TestRequestPreflight(t *testing.T) {
	host, _ := syntheticKey(t)
	for _, arm := range []bool{false, true} {
		req := bootRequest()
		req.Target.HostKey = hostLine(host)
		if arm {
			req.Target.Arch, req.Target.Firmware = "arm64", "uefi"
		}
		f, err := parse(req.Target, envelope(bootSample(arm)))
		if err != nil {
			t.Fatal(err)
		}
		release, err := artifacts.Select(req.Version, req.Target.Arch)
		if err != nil {
			t.Fatal(err)
		}
		f.AvailableBytes = (512 << 20) + 3*(release.Kernel.Size+release.Initramfs.Size)
		before, _ := json.Marshal(f)
		if err := req.Preflight(f); err != nil {
			t.Fatal("exact capacity rejected", err)
		}
		after, _ := json.Marshal(f)
		if !bytes.Equal(before, after) {
			t.Fatal("preflight mutated the observation")
		}
		f.AvailableBytes--
		if err := req.Preflight(f); !errors.Is(err, ErrPrerequisite) {
			t.Fatal("accepted insufficient RAM")
		}
	}
	req := bootRequest()
	req.Target.HostKey = hostLine(host)
	f, err := parse(req.Target, envelope(bootSample(false)))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		change func(*RAMBootRequest, *Facts)
		want   error
	}{
		{"release", func(r *RAMBootRequest, _ *Facts) { r.Version = "latest" }, artifacts.ErrUnsupported},
		{"incomplete", func(r *RAMBootRequest, _ *Facts) { r.Target.HostKey = "" }, ErrInvalidTarget},
		{"missing-id", func(r *RAMBootRequest, _ *Facts) { r.Target.Identity.UUID = "" }, ErrInvalidTarget},
		{"unsupported", func(r *RAMBootRequest, _ *Facts) { r.Target.Arch = "arm64" }, ErrUnsupported},
		{"broad-admin", func(r *RAMBootRequest, _ *Facts) { r.AdminIPv4 = netip.MustParsePrefix("0.0.0.0/0") }, ErrInvalidTarget},
		{"foreign-host", func(_ *RAMBootRequest, f *Facts) { f.Identity.UUID = uuid + "1" }, ErrIdentity},
		{"foreign-disk", func(_ *RAMBootRequest, f *Facts) { f.Identity.Bytes++ }, ErrIdentity},
		{"wrong-link", func(_ *RAMBootRequest, f *Facts) { f.Link.MAC = "02:00:00:00:00:12" }, ErrIdentity},
		{"renamed-link", func(_ *RAMBootRequest, f *Facts) { f.Link.Name = "eth1" }, ErrIdentity},
		{"unverified-host", func(_ *RAMBootRequest, f *Facts) { f.SSHHostKey = "" }, ErrIdentity},
		{"changed-ssh-port", func(_ *RAMBootRequest, f *Facts) { f.SSHPort = 2222 }, ErrIdentity},
		{"changed-ssh-user", func(_ *RAMBootRequest, f *Facts) { f.SSHUser = "debian" }, ErrIdentity},
		{"missing-file-loader", func(_ *RAMBootRequest, f *Facts) { f.KexecFileConfigured = false }, ErrPrerequisite},
		{"no-routes", func(_ *RAMBootRequest, f *Facts) { f.Link.Routes = nil }, ErrIncomplete},
		{"address", func(_ *RAMBootRequest, f *Facts) { f.Link.Address = "192.0.2.13" }, ErrIdentity},
		{"firmware", func(_ *RAMBootRequest, f *Facts) { f.Firmware = "uefi" }, ErrIdentity},
		{"new-boot", func(_ *RAMBootRequest, f *Facts) { f.BootID = uuid }, ErrIdentity},
		{"ssh-peer", func(_ *RAMBootRequest, f *Facts) { f.SSHPeerIPv4 = "198.51.100.41" }, ErrIdentity},
		{"other-os", func(_ *RAMBootRequest, f *Facts) { f.Version = "12" }, ErrUnsupported},
		{"gateway", func(_ *RAMBootRequest, f *Facts) { f.Link.Gateway = "" }, ErrIncomplete},
		{"inconsistent-memory", func(_ *RAMBootRequest, f *Facts) { f.AvailableBytes = f.MemoryBytes + 1 }, ErrIncomplete},
		{"loaded", func(_ *RAMBootRequest, f *Facts) { f.KexecLoaded = true }, ErrPrerequisite},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, observed := req, f
			tc.change(&r, &observed)
			if err := r.Preflight(observed); !errors.Is(err, tc.want) {
				t.Fatalf("expected %v, got %v", tc.want, err)
			}
		})
	}
}
