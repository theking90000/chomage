package management

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
)

// Keep diagnostics limited to a known reason or numeric HTTP status. A
// failed API check disqualifies this endpoint even if its TLS socket is up.
type apiFailure struct {
	reason    string
	transient bool
}

func (e apiFailure) Error() string { return e.reason }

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
			return false, errTransport
		}
		resp, err := tr.RoundTrip(req)
		if err != nil {
			// net/http detaches in-flight dials from request cancellation.
			// Retire abandoned dials before retrying on the same tunnel.
			tr.CloseIdleConnections()
			var invalid *tls.CertificateVerificationError
			switch {
			case errors.As(err, &invalid):
				return false, apiFailure{"certificate verification failed", false}
			case errors.Is(err, context.DeadlineExceeded):
				return false, apiFailure{"timed out", true}
			default:
				return false, apiFailure{"connection failed", true}
			}
		}
		defer resp.Body.Close()
		if code := resp.StatusCode; code != http.StatusOK {
			transient := code >= 500 || code == http.StatusTooManyRequests || code == http.StatusRequestTimeout
			return false, apiFailure{fmt.Sprintf("HTTP %d", code), transient}
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, 32))
		if err != nil || strings.TrimSpace(string(b)) != "ok" {
			return false, apiFailure{"incomplete or unexpected response", true}
		}
		return true, nil
	}
}

// Give each path a second read on the same tunnel. A lost initial
// WireGuard handshake is retried after 5s plus jitter, beyond one probe.
// Both attempts fit inside the CONNECT bridge's 10s dial budget.
func retryAPI(ready readiness) readiness {
	return func(ctx context.Context, dst netip.AddrPort) (bool, error) {
		first, cancel := context.WithTimeout(ctx, probeTimeout)
		up, err := ready(first, dst)
		cancel()
		failure, ok := err.(apiFailure)
		if up || !ok || !failure.transient {
			return up, err
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(200 * time.Millisecond):
			return ready(ctx, dst)
		}
	}
}

// Decide before forwarding any client bytes. CONNECT and native client-go
// use the same path on every new API connection. Never replay a request.
func routeAPI(c instance.Config, ready readiness, direct dialer) dialer {
	return func(ctx context.Context, dst netip.AddrPort) (net.Conn, error) {
		if dst.Port() == 6443 {
			name, err := selectEndpoint(ctx, c, 6443, ready, false)
			if err != nil {
				return nil, err
			}
			dst = netip.AddrPortFrom(netip.MustParseAddr(c.NodeAddress(name)), 6443)
		}
		return direct(ctx, dst)
	}
}
