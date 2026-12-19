package management

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"

	"github.com/theking90000/chomage/configuration/intent"
)

// Probe through the exact WireGuard peer, bypassing failover itself. A TCP
// listener may be up while this API server is still waiting for etcd.
func apiReadiness(client *tls.Config, targets destinations, direct dialer) readiness {
	tr := &http.Transport{
		TLSClientConfig:   client,
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			dst, err := netip.ParseAddrPort(address)
			if err != nil || network != "tcp" || !targets[dst.Addr()] || dst.Port() != 6443 {
				return nil, errTransport
			}
			return direct(ctx, dst)
		},
	}
	return func(ctx context.Context, dst netip.AddrPort) (bool, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+dst.String()+"/readyz", nil)
		if err != nil {
			return false, nil
		}
		resp, err := tr.RoundTrip(req)
		if err != nil {
			return false, nil
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(io.LimitReader(resp.Body, 32))
		return err == nil && resp.StatusCode == http.StatusOK && strings.TrimSpace(string(b)) == "ok", nil
	}
}

// Decide before forwarding any client bytes. CONNECT and native client-go
// use the same path on every new API connection. Never replay a request.
func routeAPI(c intent.Config, ready readiness, direct dialer) dialer {
	return func(ctx context.Context, dst netip.AddrPort) (net.Conn, error) {
		if dst.Port() == 6443 {
			name, err := selectEndpoint(ctx, c, 6443, ready, false)
			if err != nil {
				return nil, err
			}
			dst = netip.AddrPortFrom(netip.MustParseAddr(c.ClientAddress(name)), 6443)
		}
		return direct(ctx, dst)
	}
}
