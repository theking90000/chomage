// Package transport opens Kubernetes clients over an authenticated WireGuard route.
package transport

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"sync/atomic"
	"time"

	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"

	"github.com/theking90000/chomage/packages/network"
)

// Client uses either client-go's shared transport or a private WireGuard route.
type Client struct {
	dynamic.Interface
	cancel context.CancelFunc
	done   chan struct{}
}

// Close releases the private transport. It is also closed on context cancellation
// or expiry of the temporary client certificate.
func (c *Client) Close() {
	if c.cancel == nil {
		return // client-go manages the shared transport.
	}
	c.cancel()
	<-c.done
}

// Open confines the client to the supplied servers and certificate lifetime.
func Open(ctx context.Context, device *network.Client, addresses []netip.Addr, auth *tls.Config) (*Client, error) {
	if device == nil || len(addresses) == 0 || auth == nil || len(auth.Certificates) == 0 || auth.Certificates[0].Leaf == nil {
		return nil, errors.New("incomplete Kubernetes route or client identity")
	}
	life, cancel := context.WithDeadline(ctx, auth.Certificates[0].Leaf.NotAfter)
	endpoints := servers{life: life, device: device, addresses: addresses, auth: auth}
	transport := &http.Transport{DialTLSContext: endpoints.dial, IdleConnTimeout: 30 * time.Second}
	httpClient := &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	api, err := dynamic.NewForConfigAndClient(&rest.Config{Host: "https://" + auth.ServerName + ":6443"}, httpClient)
	if err != nil || life.Err() != nil {
		cancel()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("cannot initialize Kubernetes client")
	}
	c := &Client{Interface: api, cancel: cancel, done: make(chan struct{})}
	context.AfterFunc(life, func() {
		transport.CloseIdleConnections()
		close(c.done)
	})
	return c, nil
}

type servers struct {
	life      context.Context
	device    *network.Client
	addresses []netip.Addr
	auth      *tls.Config
	next      atomic.Uint32
}

// Close active requests and watches on client expiry without closing the
// shared device. Disarm the callback when HTTP closes the connection first.
type clientConn struct {
	net.Conn
	stop func() bool
}

func (c *clientConn) Close() error {
	c.stop()
	return c.Conn.Close()
}

// Fail over while opening a connection, before any Kubernetes request is
// sent. Never redirect a request or replay a write after an uncertain result.
func (s *servers) dial(ctx context.Context, _, addr string) (net.Conn, error) {
	if addr != s.auth.ServerName+":6443" {
		return nil, errors.New("unexpected Kubernetes API destination")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(s.life, cancel)
	defer stop()
	start := s.next.Add(1) - 1
	var failures []error
	for i := range s.addresses {
		if err := s.life.Err(); err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		ip := s.addresses[(int(start)+i)%len(s.addresses)]
		dst := netip.AddrPortFrom(ip, 6443)
		attempt, stop := context.WithTimeout(ctx, 5*time.Second)
		raw, err := s.device.DialTCP(attempt, dst)
		if err == nil {
			socket := &clientConn{Conn: raw, stop: context.AfterFunc(s.life, func() { raw.Close() })}
			conn := tls.Client(socket, s.auth)
			err = conn.HandshakeContext(attempt)
			if err == nil {
				stop()
				return conn, nil
			}
			socket.Close()
			var verify *tls.CertificateVerificationError
			if errors.As(err, &verify) {
				stop()
				return nil, fmt.Errorf("verify Kubernetes server at %s: %w", dst, err)
			}
		}
		stop()
		failures = append(failures, fmt.Errorf("connect Kubernetes API at %s: %w", dst, err))
	}
	return nil, errors.Join(failures...)
}
