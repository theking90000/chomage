package management

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
)

// Exercise the actual readiness, reconnect and forwarding path against
// private logical addresses. No Kubernetes or Talos services run here.
func TestKubernetesReconnect(t *testing.T) {
	c := gatewayFixture()
	c.Machines["c"] = intent.Machine{Role: "controlplane"}
	c.Tunnel.Peers["c"] = intent.TunnelPeer{Address: "10.68.0.4"}
	c.Tunnel.Members["10.68.0.4"] = intent.NetworkMember{Machine: "c", Address: "10.68.0.4", Endpoint: "192.0.2.4:51820"}
	identity := testTLS(t)
	client := identity.Clone()
	client.ServerName = intent.KubernetesServerName
	targets := destinations{}
	servers := map[netip.Addr]string{}
	var offline, unready atomic.Value
	var writes atomic.Int32
	var value atomic.Value
	for _, name := range c.ControlPlanes() {
		ip := netip.MustParseAddr(c.ClientAddress(name))
		s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if len(r.TLS.VerifiedChains) == 0 {
				t.Error("missing verified client certificate")
			}
			if r.URL.Path == "/readyz" && r.Method == "GET" {
				if unready.Load() == name {
					http.Error(w, "not ready", http.StatusServiceUnavailable)
				} else {
					io.WriteString(w, "ok")
				}
				return
			}
			if unready.Load() == name {
				t.Error("forwarded client bytes to an unready server", name)
			}
			w.Header().Set("Backend", name)
			switch r.Method {
			case "POST":
				writes.Add(1)
				data, _ := io.ReadAll(r.Body)
				value.Store(string(data))
			case "GET":
				fmt.Fprint(w, value.Load())
			default:
				t.Error("unexpected request")
			}
		}))
		s.TLS = identity.Clone()
		s.StartTLS()
		defer s.Close()
		targets[ip], servers[ip] = true, s.Listener.Addr().String()
	}
	direct := func(ctx context.Context, dst netip.AddrPort) (net.Conn, error) {
		if !targets.allows(dst) || dst.Port() != 6443 {
			t.Error("unexpected destination", dst)
			return nil, io.EOF
		}
		if offline.Load() == dst.Addr() {
			return nil, io.EOF
		}
		return (&net.Dialer{}).DialContext(ctx, "tcp", servers[dst.Addr()])
	}
	ready := apiReadiness(client, targets, direct)
	dial := routeAPI(c, ready, direct)
	tr := &http.Transport{TLSClientConfig: client, DisableKeepAlives: true, DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		return dial(ctx, netip.MustParseAddrPort(address))
	}}
	defer tr.CloseIdleConnections()
	const url = "https://10.68.0.1:6443/api/v1/namespaces/test/configmaps"
	for _, name := range c.ControlPlanes() {
		ip := netip.MustParseAddr(c.ClientAddress(name))
		for _, failure := range []string{"offline", "unready"} {
			t.Run(name+"/"+failure, func(t *testing.T) {
				if failure == "offline" {
					offline.Store(ip)
				} else {
					unready.Store(name)
				}
				dst := netip.AddrPortFrom(ip, 6443)
				if ok, err := ready(t.Context(), dst); err != nil || ok {
					t.Fatal("failed backend passed readiness", err)
				}
				before := writes.Load()
				for _, method := range []string{"POST", "GET"} {
					var payload io.Reader
					if method == "POST" {
						payload = strings.NewReader(t.Name())
					}
					req, err := http.NewRequestWithContext(t.Context(), method, url, payload)
					if err != nil {
						t.Fatal(err)
					}
					res, err := tr.RoundTrip(req)
					if err != nil {
						t.Fatal(err)
					}
					b, err := io.ReadAll(res.Body)
					res.Body.Close()
					if err != nil || res.StatusCode != 200 || res.Header.Get("Backend") == name || (method == "GET" && string(b) != t.Name()) {
						t.Fatal("request did not reach a surviving API", err)
					}
				}
				if writes.Load() != before+1 {
					t.Fatal("write lost or replayed")
				}
				offline.Store(netip.Addr{})
				unready.Store("")
				if ok, err := ready(t.Context(), dst); err != nil || !ok {
					t.Fatal("returning API not eligible", err)
				}
				// Pin this verification read to the returning endpoint. A
				// successful read via failover alone cannot prove recovery.
				check := tr.Clone()
				check.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
					return direct(ctx, dst)
				}
				req, err := http.NewRequestWithContext(t.Context(), "GET", url, nil)
				if err != nil {
					t.Fatal(err)
				}
				res, err := check.RoundTrip(req)
				if err != nil {
					t.Fatal(err)
				}
				b, err := io.ReadAll(res.Body)
				res.Body.Close()
				if err != nil || res.Header.Get("Backend") != name || string(b) != t.Name() {
					t.Fatal("returning backend could not serve the write", err)
				}
			})
		}
	}
}
