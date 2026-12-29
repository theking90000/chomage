package kubernetes

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"reflect"
	"sync/atomic"
	"syscall"
	"time"

	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/network"
	"github.com/theking90000/chomage/packages/talos"
	"github.com/theking90000/chomage/packages/talosenrollment"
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

type kubeconfigKey struct{}

// WithKubeconfig explicitly selects the target API independently of Resources.
func WithKubeconfig(ctx context.Context, config []byte) context.Context {
	return context.WithValue(ctx, kubeconfigKey{}, bytes.Clone(config))
}

// ClientFromContext uses the supplied kubeconfig or, when none was supplied,
// the cluster and WireGuard route declared in Resources.
func ClientFromContext(ctx context.Context) (*Client, error) {
	if config, ok := ctx.Value(kubeconfigKey{}).([]byte); ok {
		cfg, err := clientcmd.RESTConfigFromKubeConfig(config)
		if err != nil {
			return nil, err
		}
		api, err := dynamic.NewForConfig(cfg)
		if err != nil {
			return nil, err
		}
		return &Client{Interface: api}, nil
	}
	route, err := talosenrollment.KubernetesEndpoints(ctx)
	if err != nil {
		return nil, err
	}
	auth, err := talos.KubernetesClientTLS(ctx, route.Configuration, 10*time.Minute)
	if err != nil {
		return nil, fmt.Errorf("issue Kubernetes admin certificate for Cluster/%s: %w", route.Cluster, err)
	}
	device, err := network.ClientFromContext(ctx, route.AccessFrom)
	if err != nil {
		return nil, fmt.Errorf("open Kubernetes route to Cluster/%s: %w", route.Cluster, err)
	}
	fresh, err := talosenrollment.KubernetesEndpoints(ctx)
	if err != nil {
		return nil, err
	}
	if device.Revision() != route.Source.Revision || !reflect.DeepEqual(route, fresh) {
		return nil, errors.New("Kubernetes route changed during client setup")
	}
	life, cancel := context.WithDeadline(ctx, auth.Certificates[0].Leaf.NotAfter)
	endpoints := servers{life: life, device: device, addresses: route.Addresses, auth: auth}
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

// Reconciler scopes one pass to the declared Kubernetes target. Without a
// target there are no objects in scope. Unavailable client prerequisites block this pass.
type Reconciler func(context.Context, dynamic.Interface) (base.Result, error)

func (r Reconciler) Reconcile(ctx context.Context) (base.Result, error) {
	slog.DebugContext(ctx, "Kubernetes client setup started")
	start := time.Now()
	client, err := ClientFromContext(ctx)
	slog.DebugContext(ctx, "Kubernetes client setup finished", "duration", time.Since(start), "failed", err != nil && !errors.Is(err, talosenrollment.ErrNoKubernetes))
	if errors.Is(err, talosenrollment.ErrNoKubernetes) {
		return base.Result{State: base.Converged}, nil
	}
	if err != nil {
		if ctx.Err() != nil {
			return base.Result{}, ctx.Err()
		}
		// A sibling may still be publishing the declarations needed for access.
		return base.Result{State: base.Blocked, Message: err.Error()}, nil
	}
	defer client.Close()
	result, err := r(ctx, client)
	if ctx.Err() != nil {
		return base.Result{}, ctx.Err()
	}
	// A declared API may still be starting. Keep sibling results visible
	// while the runner waits for a fresh observation.
	// WireGuard reports TCP connect failures without a syscall errno.
	var op *net.OpError
	var request *url.Error
	if errors.As(err, &request) && (errors.Is(request, context.DeadlineExceeded) ||
		errors.Is(request, syscall.ETIMEDOUT) || errors.Is(request, syscall.ECONNREFUSED) ||
		errors.Is(request, syscall.EHOSTUNREACH) || errors.Is(request, syscall.ENETUNREACH) ||
		(errors.As(request, &op) && op.Op == "connect" && op.Net == "tcp")) {
		return base.Result{State: base.Unknown, Message: "Kubernetes API unavailable: " + request.Err.Error()}, nil
	}
	return result, err
}
