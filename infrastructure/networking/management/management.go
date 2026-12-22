// Package management connects platform clients to private control planes. WireGuard
// and its IP stack live inside this process. No host configuration, routes,
// DNS, administrator permissions or persistent key files are involved.
package management

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun/netstack"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/networking"
)

type KeySource interface {
	OperatorKey(intent.Config) ([]byte, error)
	TalosTLS(intent.Config) (*tls.Config, error)
	KubernetesTLS(intent.Config) (*tls.Config, error)
}

var (
	errTransport = errors.New("cannot establish the private operator transport")
	errPeerBusy  = errors.New("WireGuard recovery peer is busy on this workstation. Wait for the other command to finish or stop a running watcher such as chomage watch relays")
)

// Two tunnels with one identity would compete for the peer's return traffic.
// A Linux abstract socket reserves a name across checkouts in this network
// namespace. It never listens, creates no file and disappears on process exit.
func lockRecoveryPeer(public string) (func(), error) {
	fd, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("cannot create WireGuard recovery lock, %w", err)
	}
	name := fmt.Sprintf("@chomage-recovery-%x", sha256.Sum256([]byte(public)))
	if err := syscall.Bind(fd, &syscall.SockaddrUnix{Name: name}); err != nil {
		syscall.Close(fd)
		if err == syscall.EADDRINUSE {
			return nil, errPeerBusy
		}
		return nil, fmt.Errorf("cannot reserve WireGuard recovery peer, %w", err)
	}
	return sync.OnceFunc(func() { syscall.Close(fd) }), nil
}

// Open binds the recovery peer and declared API endpoints to this context.
// Its caller must close the transport after the last client exits.
func Open(ctx context.Context, c intent.Config, source KeySource) (context.Context, func(), error) {
	t := c.Tunnel
	if !t.HasManagementPeer() {
		return ctx, nil, errTransport
	}
	if err := ctx.Err(); err != nil {
		return ctx, nil, err
	}
	if source == nil || c.ValidateAccess() != nil {
		return ctx, nil, errTransport
	}
	key, err := source.OperatorKey(c)
	defer clear(key)
	if err != nil {
		return ctx, nil, err
	}
	public, err := networking.PublicKey(key)
	if err != nil || public != t.Operator.PublicKey {
		return ctx, nil, errTransport
	}
	local, err := netip.ParseAddr(t.Operator.Address)
	if err != nil {
		return ctx, nil, errTransport
	}
	targets, peers, err := recoveryPeers(c)
	if err != nil {
		return ctx, nil, err
	}
	release, err := lockRecoveryPeer(public)
	if err != nil {
		return ctx, nil, err
	}
	dial, closeDevice, err := openTunnel(local, key, peers)
	if err != nil {
		release()
		return ctx, nil, err
	}
	closeTunnel := func() { closeDevice(); release() }
	if len(c.ControlPlanes()) > 1 {
		client, err := source.TalosTLS(c)
		if err != nil {
			closeTunnel()
			return ctx, nil, err
		}
		ctx = context.WithValue(ctx, talosKey{}, talosReadiness(client, targets, dial))
		api, err := source.KubernetesTLS(c)
		if err != nil {
			closeTunnel()
			return ctx, nil, err
		}
		ready := apiReadiness(api, targets, dial)
		ctx = context.WithValue(ctx, readinessKey{}, ready)
		dial = routeAPI(c, ready, dial)
	}
	out, stop, err := listen(ctx, targets, dial)
	if err != nil {
		closeTunnel()
		return ctx, nil, errTransport
	}
	out = context.WithValue(out, directKey{}, dialer(func(ctx context.Context, dst netip.AddrPort) (net.Conn, error) {
		if !targets.allows(dst) {
			return nil, errTransport
		}
		conn, err := dial(ctx, dst)
		// gonet reports a refused TCP connection as text, without an errno.
		// Preserve the distinction between an unopened port and a TLS failure.
		var op *net.OpError
		if errors.As(err, &op) && op.Op == "connect" && op.Net == "tcp" && op.Err.Error() == "connection was refused" {
			return nil, syscall.ECONNREFUSED
		}
		return conn, err
	}))
	return out, func() { stop(); closeTunnel() }, nil
}

func openTunnel(local netip.Addr, key, peers []byte) (dialer, func(), error) {
	tun, stack, err := netstack.CreateNetTUN([]netip.Addr{local}, nil, networking.WireGuardMTU)
	if err != nil {
		return nil, nil, errTransport
	}
	wg := device.NewDevice(tun, conn.NewDefaultBind(), device.NewLogger(device.LogLevelSilent, ""))
	conf := fmt.Appendf(nil, "private_key=%x\n%s", key, peers)
	defer clear(conf)
	if wg.IpcSetOperation(bytes.NewReader(conf)) != nil || wg.Up() != nil {
		wg.Close()
		return nil, nil, errTransport
	}
	dial := func(ctx context.Context, dst netip.AddrPort) (net.Conn, error) {
		return stack.DialContextTCPAddrPort(ctx, dst)
	}
	return dial, wg.Close, nil
}

// OpenBootPeer isolates a single temporary Talos API from both the host
// network stack and the long-lived cluster management tunnel.
func OpenBootPeer(local, remote netip.Addr, endpoint netip.AddrPort, key, remoteKey []byte) (func(context.Context, string) (net.Conn, error), func(), error) {
	peer := fmt.Appendf(nil, "public_key=%x\nendpoint=%s\nallowed_ip=%s/32\n", remoteKey, endpoint, remote)
	dial, closeTunnel, err := openTunnel(local, key, peer)
	if err != nil {
		return nil, nil, err
	}
	dst := netip.AddrPortFrom(remote, 50000)
	return func(ctx context.Context, address string) (net.Conn, error) {
		if address != dst.String() {
			return nil, errTransport
		}
		return dial(ctx, dst)
	}, closeTunnel, nil
}

type destinations map[netip.Addr]bool

func (d destinations) allows(dst netip.AddrPort) bool {
	return d[dst.Addr()] && (dst.Port() == 50000 || dst.Port() == 6443)
}

// A listener on a worker or an external peer grants no management route.
// WireGuard authenticates each control plane directly on its own /32.
func recoveryPeers(c intent.Config) (destinations, []byte, error) {
	t := c.Tunnel
	targets := destinations{}
	var peers []byte
	for _, name := range c.ControlPlanes() {
		peer := t.Peers[name]
		m := t.Members[peer.Address]
		if m.Endpoint == "" {
			continue
		}
		ip, err := netip.ParseAddr(peer.Address)
		ep, parseErr := netip.ParseAddrPort(m.Endpoint)
		key, keyErr := base64.StdEncoding.Strict().DecodeString(peer.PublicKey)
		if err != nil || !ip.Is4() || !ip.IsPrivate() || m.Machine != name || m.Address != peer.Address ||
			parseErr != nil || !intent.TransportSource(ep.Addr().String()) || !intent.TunnelUDPPort(int(ep.Port())) || ep.Port() == 4789 ||
			keyErr != nil || len(key) != 32 || c.NodeAddress(name) != peer.Address {
			return nil, nil, errTransport
		}
		targets[ip] = true
		peers = fmt.Appendf(peers, "public_key=%x\nendpoint=%s\nallowed_ip=%s/32\n", key, ep, ip)
	}
	if len(targets) == 0 {
		return nil, nil, errTransport
	}
	return targets, peers, nil
}

// Select probes only declared control planes, before sending a command.
// A successful read does not establish hardware identity or membership.
func Select(ctx context.Context, c intent.Config, port uint16) (string, error) {
	t := c.Tunnel
	if !t.HasManagementPeer() || (port != 50000 && port != 6443) {
		return "", errTransport
	}
	planes := c.ControlPlanes()
	if len(planes) == 1 && planes[0] == t.Hub {
		// The initial installation may precede the first listener.
		return t.Hub, nil
	}
	ready, ok := endpointCheck(ctx, port)
	if !ok {
		return "", errTransport
	}
	return selectEndpoint(ctx, c, port, ready, port == 50000)
}

// SelectForEnrollment also requires a working Talos proxy. An incoming
// member can answer Talos before Kubernetes has joined, and a working
// Kubernetes listener alone cannot establish that Talos is responsive.
func SelectForEnrollment(ctx context.Context, c intent.Config) (string, error) {
	if len(c.ControlPlanes()) <= 1 {
		return Select(ctx, c, 6443)
	}
	api, ok := endpointCheck(ctx, 6443)
	talos, authorized := endpointCheck(ctx, 50000)
	if !ok || !authorized || !c.Tunnel.HasManagementPeer() {
		return "", errTransport
	}
	check := func(ctx context.Context, dst netip.AddrPort) (bool, error) {
		if up, err := api(ctx, dst); err != nil || !up {
			return false, err
		}
		return talos(ctx, netip.AddrPortFrom(dst.Addr(), 50000))
	}
	name, err := selectEndpoint(ctx, c, 6443, check, true)
	if err != nil {
		return "", fmt.Errorf("enrollment needs a private control plane serving both Kubernetes and authenticated Talos, %w", err)
	}
	return name, nil
}

func endpointCheck(ctx context.Context, port uint16) (readiness, bool) {
	if port == 50000 {
		ready, ok := ctx.Value(talosKey{}).(readiness)
		return ready, ok
	}
	ready, ok := ctx.Value(readinessKey{}).(readiness)
	return ready, ok
}

type readiness func(context.Context, netip.AddrPort) (bool, error)
type talosKey struct{}
type readinessKey struct{}

const probeTimeout = 4 * time.Second

func selectEndpoint(ctx context.Context, c intent.Config, port uint16, ready readiness, needsTalos bool) (string, error) {
	t := c.Tunnel
	planes := c.ControlPlanes()
	timeout := probeTimeout
	if !needsTalos {
		timeout = 2 * probeTimeout
		ready = retryAPI(ready)
	}
	wait, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	type probe struct {
		name string
		up   bool
		err  error
	}
	results := make(chan probe, len(planes))
	pending := 0
	for _, name := range planes {
		ip, err := netip.ParseAddr(c.NodeAddress(name))
		if err != nil || t.Members[ip.String()].Machine != name || t.Members[ip.String()].Endpoint == "" {
			continue
		}
		pending++
		go func() {
			up, err := ready(wait, netip.AddrPortFrom(ip, port))
			results <- probe{name, up, err}
		}()
	}
	var candidate string
	var failures []string
	for range pending {
		result := <-results
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if failure, ok := result.err.(apiFailure); ok {
			failures = append(failures, result.name+" "+failure.reason)
			continue
		}
		if result.err != nil {
			return "", fmt.Errorf("control plane %s, %w", result.name, result.err)
		}
		if result.up {
			if !needsTalos || result.name == t.Hub {
				return result.name, nil
			}
			if candidate == "" || result.name < candidate {
				candidate = result.name
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if candidate == "" {
		if port == 50000 {
			return "", errors.New("control plane state unknown, no authenticated Talos version read succeeded on private port 50000, verify WireGuard endpoints and recovery access")
		}
		if pending > 0 && len(failures) == pending {
			slices.Sort(failures)
			return "", fmt.Errorf("control plane state unknown, Kubernetes /readyz failed (%s), verify the declared WireGuard endpoints and recovery access", strings.Join(failures, ", "))
		}
		return "", errors.New("control plane state unknown, no candidate passed the required API checks, verify the declared WireGuard endpoints and recovery access")
	}
	return candidate, nil
}

type directKey struct{}

// DialContext keeps native clients on the same restricted WireGuard route as the CLI.
func DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	if network != "tcp" {
		return nil, errTransport
	}
	return Dial(ctx, ctx, address)
}

func Dial(scope, ctx context.Context, address string) (net.Conn, error) {
	if dial, ok := scope.Value(directKey{}).(dialer); ok {
		dst, err := netip.ParseAddrPort(address)
		if err != nil {
			return nil, errTransport
		}
		return dial(ctx, dst)
	}
	return (&net.Dialer{}).DialContext(ctx, "tcp", address)
}
