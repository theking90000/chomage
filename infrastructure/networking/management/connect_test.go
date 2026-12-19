package management

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
)

// Both sides are pipes. No DNS, TCP listener or WireGuard peer is needed.
func TestCONNECTScope(t *testing.T) {
	targets := destinations{netip.MustParseAddr("10.68.0.1"): true, netip.MustParseAddr("10.68.0.3"): true}
	for _, dst := range []string{"10.68.0.1:50000", "10.68.0.1:6443", "10.68.0.3:50000", "10.68.0.3:6443", "10.68.0.1:22", "10.68.0.2:50000", "host:6443", "127.0.0.1:6443", "10.68.0.1:06443"} {
		t.Run(dst, func(t *testing.T) {
			allowed := dst == "10.68.0.1:50000" || dst == "10.68.0.1:6443" || dst == "10.68.0.3:6443" || dst == "10.68.0.3:50000"
			client, server := net.Pipe()
			defer client.Close()
			_ = client.SetDeadline(time.Now().Add(2 * time.Second))
			done := make(chan struct{})
			go func() {
				defer close(done)
				bridge(t.Context(), server, targets, func(_ context.Context, address netip.AddrPort) (net.Conn, error) {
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
		bridge(ctx, server, destinations{netip.MustParseAddr("10.68.0.1"): true}, func(context.Context, netip.AddrPort) (net.Conn, error) {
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

func gatewayFixture() intent.Config {
	return intent.Config{
		Machines: map[string]intent.Machine{"a": {Role: "controlplane"}, "b": {Role: "controlplane"}, "worker": {Role: "worker"}},
		Tunnel: &intent.Tunnel{
			Operator: &intent.TunnelPeer{Address: "10.68.0.254"},
			Hub:      "a", Endpoint: "192.0.2.1:51820",
			Peers: map[string]intent.TunnelPeer{"a": {Address: "10.68.0.1"}, "b": {Address: "10.68.0.2"}, "worker": {Address: "10.68.0.3"}},
			Members: intent.Topology{
				"10.68.0.1": {Machine: "a", Address: "10.68.0.1", Endpoint: "192.0.2.1:51820"},
				"10.68.0.2": {Machine: "b", Address: "10.68.0.2", Endpoint: "192.0.2.2:51820"},
				"10.68.0.3": {Machine: "worker", Address: "10.68.0.3", Endpoint: "192.0.2.3:51820"},
			},
		},
	}
}

func TestSelectSurvivingControlPlane(t *testing.T) {
	c := gatewayFixture()
	ctx := context.WithValue(t.Context(), directKey{}, dialer(func(_ context.Context, address netip.AddrPort) (net.Conn, error) {
		if address.Addr().String() == "10.68.0.3" {
			t.Error("attempted management through worker")
		}
		if address.String() != "10.68.0.2:50000" {
			return nil, io.EOF
		}
		a, b := net.Pipe()
		b.Close()
		return a, nil
	}))
	if name, err := Select(ctx, c, 50000); err != nil || name != "b" {
		t.Fatal(name, err)
	}
	if _, err := Select(ctx, c, 6443); err == nil {
		t.Fatal("selected an unavailable API")
	}
}

func TestKubernetesReconnect(t *testing.T) {
	c := gatewayFixture()
	a, b := netip.MustParseAddrPort("10.68.0.1:6443"), netip.MustParseAddrPort("10.68.0.2:6443")
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/readyz" {
			t.Error("unexpected probe")
		}
		io.WriteString(w, "ok")
	}))
	defer server.Close()
	client := server.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	client.ServerName = "127.0.0.1"
	for _, want := range []netip.AddrPort{a, b, a} {
		ready := apiReadiness(client, destinations{a.Addr(): true, b.Addr(): true}, func(ctx context.Context, dst netip.AddrPort) (net.Conn, error) {
			if dst != want {
				return nil, io.EOF
			}
			return (&net.Dialer{}).DialContext(ctx, "tcp", server.Listener.Addr().String())
		})
		var got netip.AddrPort
		dial := routeAPI(c, ready, func(_ context.Context, dst netip.AddrPort) (net.Conn, error) {
			got = dst
			return nil, io.EOF
		})
		dial(t.Context(), a)
		if got != want {
			t.Fatalf("reconnect chose %v, want %v", got, want)
		}
	}
}
