package management

import (
	"context"
	"io"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"
)

// Both sides are pipes. No DNS, TCP listener or WireGuard peer is needed.
func TestCONNECTScope(t *testing.T) {
	hub := netip.MustParseAddr("10.68.0.1")
	for _, dst := range []string{"10.68.0.1:50000", "10.68.0.1:6443", "10.68.0.1:22", "10.68.0.2:50000", "host:6443", "127.0.0.1:6443", "10.68.0.1:06443"} {
		t.Run(dst, func(t *testing.T) {
			allowed := dst == "10.68.0.1:50000" || dst == "10.68.0.1:6443"
			client, server := net.Pipe()
			defer client.Close()
			_ = client.SetDeadline(time.Now().Add(2 * time.Second))
			done := make(chan struct{})
			go func() {
				defer close(done)
				bridge(t.Context(), server, hub, func(_ context.Context, address netip.AddrPort) (net.Conn, error) {
					if !allowed || address.String() != dst {
						t.Errorf("unauthorized destination %s", address)
						return nil, io.EOF
					}
					remote, peer := net.Pipe()
					go func() { defer peer.Close(); _, _ = io.CopyN(peer, peer, 5) }()
					return remote, nil
				})
			}()
			_, _ = io.WriteString(client, "CONNECT "+dst+" HTTP/1.1\r\nHost: "+dst+"\r\n\r\nhello")
			b, _ := io.ReadAll(client)
			<-done
			if allowed && !strings.HasSuffix(string(b), "\r\n\r\nhello") || !allowed && len(b) != 0 {
				t.Fatal("incorrect forwarding")
			}
		})
	}
}

func TestCancelStalledTunnel(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	remote, peer := net.Pipe()
	defer peer.Close() // Don't read from the tunnel. Both directions must unblock.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		bridge(ctx, server, netip.MustParseAddr("10.68.0.1"), func(context.Context, netip.AddrPort) (net.Conn, error) {
			return remote, nil
		})
	}()
	_ = client.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.WriteString(client, "CONNECT 10.68.0.1:6443 HTTP/1.1\r\nHost: 10.68.0.1:6443\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(client, make([]byte, len("HTTP/1.1 200 Connection Established\r\n\r\n"))); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Write([]byte("blocked")); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("cancellation did not unblock the relay")
	}
}
