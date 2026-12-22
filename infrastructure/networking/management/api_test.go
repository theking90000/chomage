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
	"testing/synctest"
	"time"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/api"
	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
)

// One preferred gateway is down, one survivor is directly reachable
// and the third control plane has only an outbound WireGuard path.
func TestKubernetesSingleSurvivingGateway(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := gatewayFixture()
		c.Machines["c"] = coreapi.Machine{Role: "controlplane"}
		c.Tunnel.Peers["c"] = networkplan.WireGuardPeer{Address: "10.68.0.4"}
		c.Tunnel.Members["10.68.0.4"] = networkingapi.NetworkMember{Machine: "c", Address: "10.68.0.4"}
		hub := netip.MustParseAddrPort("10.68.0.1:6443")
		survivor := netip.MustParseAddrPort("10.68.0.2:6443")
		start := time.Now()
		var probes atomic.Int32
		ready := readiness(func(ctx context.Context, dst netip.AddrPort) (bool, error) {
			switch dst {
			case hub:
				<-ctx.Done()
				return false, apiFailure{"timed out", true}
			case survivor:
				probes.Add(1)
				select {
				case <-ctx.Done():
					return false, apiFailure{"timed out", true}
				case <-time.After(5500*time.Millisecond - time.Since(start)):
					return true, nil
				}
			default:
				t.Error("probed an ineligible peer", dst)
				return false, errTransport
			}
		})
		ctx := context.WithValue(t.Context(), readinessKey{}, ready)
		if name, err := Select(ctx, c, 6443); name != "b" || err != nil || probes.Load() != 2 || time.Since(start) != 5500*time.Millisecond {
			t.Fatal("fresh client did not select the first ready API", name, err, probes.Load(), time.Since(start))
		}
		dials := 0
		dial := routeAPI(c, ready, func(_ context.Context, dst netip.AddrPort) (net.Conn, error) {
			dials++
			if dst != survivor {
				t.Error("incorrect route", dst)
			}
			return nil, io.EOF
		})
		if _, err := dial(ctx, hub); err != io.EOF || dials != 1 || probes.Load() != 3 || time.Since(start) != 5500*time.Millisecond {
			t.Fatal("reconnect delayed or retried a client dial", err, dials, probes.Load())
		}
	})
}

func TestKubernetesProbeRefusal(t *testing.T) {
	var attempts atomic.Int32
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		http.Error(w, "private response", http.StatusForbidden)
	}))
	s.TLS = testTLS(t)
	client := s.TLS.Clone()
	client.ServerName = instance.KubernetesServerName
	s.StartTLS()
	defer s.Close()
	targets := destinations{netip.MustParseAddr("10.68.0.1"): true, netip.MustParseAddr("10.68.0.2"): true}
	ready := apiReadiness(client, targets, func(ctx context.Context, dst netip.AddrPort) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", s.Listener.Addr().String())
	})
	ctx := context.WithValue(t.Context(), readinessKey{}, ready)
	if name, err := Select(ctx, gatewayFixture(), 6443); name != "" || err == nil ||
		!strings.Contains(err.Error(), "a HTTP 403, b HTTP 403") || strings.Contains(err.Error(), "private response") || attempts.Load() != 2 {
		t.Fatal("authorization refusal hidden, leaked or retried", name, err, attempts.Load())
	}
}

func TestKubernetesProbeDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dst := netip.MustParseAddrPort("10.68.0.2:6443")
		var stopped atomic.Int32
		ready := apiReadiness(testTLS(t), destinations{dst.Addr(): true}, func(ctx context.Context, dst netip.AddrPort) (net.Conn, error) {
			<-ctx.Done()
			stopped.Add(1)
			return nil, ctx.Err()
		})
		ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
		defer cancel()
		start := time.Now()
		if ok, err := retryAPI(ready)(ctx, dst); ok || err == nil || time.Since(start) != 6*time.Second {
			t.Fatal("probe ignored caller deadline", ok, err)
		}
		synctest.Wait()
		if stopped.Load() != 2 {
			t.Fatal("abandoned dial left open", stopped.Load())
		}
	})
}

// Exercise the actual readiness, reconnect and forwarding path against
// private logical addresses. No Kubernetes or Talos services run here.
func TestKubernetesReconnect(t *testing.T) {
	c := gatewayFixture()
	c.Machines["c"] = coreapi.Machine{Role: "controlplane"}
	c.Tunnel.Peers["c"] = networkplan.WireGuardPeer{Address: "10.68.0.4"}
	c.Tunnel.Members["10.68.0.4"] = networkingapi.NetworkMember{Machine: "c", Address: "10.68.0.4", Endpoint: "192.0.2.4:51820"}
	identity := testTLS(t)
	client := identity.Clone()
	client.ServerName = instance.KubernetesServerName
	targets := destinations{}
	servers := map[netip.Addr]string{}
	var offline, unready atomic.Value
	var writes atomic.Int32
	var value atomic.Value
	for _, name := range c.ControlPlanes() {
		ip := netip.MustParseAddr(c.NodeAddress(name))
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
		ip := netip.MustParseAddr(c.NodeAddress(name))
		for _, failure := range []string{"offline", "unready"} {
			t.Run(name+"/"+failure, func(t *testing.T) {
				if failure == "offline" {
					offline.Store(ip)
				} else {
					unready.Store(name)
				}
				dst := netip.AddrPortFrom(ip, 6443)
				ok, err := ready(t.Context(), dst)
				if failed, classified := err.(apiFailure); ok || !classified || !failed.transient {
					t.Fatal("expected a transient readiness failure", err)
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
