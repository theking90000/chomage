// Package management connects platform clients to private control planes. WireGuard
// and its IP stack live inside this process. No host configuration, routes,
// DNS, administrator permissions or persistent key files are involved.
package management

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/netip"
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
	KubernetesTLS(intent.Config) (*tls.Config, error)
}

var errTransport = errors.New("cannot establish the private operator transport")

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
	tun, stack, err := netstack.CreateNetTUN([]netip.Addr{local}, nil, 1420)
	if err != nil {
		return ctx, nil, errTransport
	}
	wg := device.NewDevice(tun, conn.NewDefaultBind(), device.NewLogger(device.LogLevelSilent, ""))
	conf := fmt.Appendf(nil, "private_key=%x\n%s", key, peers)
	defer clear(conf)
	if wg.IpcSetOperation(bytes.NewReader(conf)) != nil || wg.Up() != nil {
		wg.Close()
		return ctx, nil, errTransport
	}
	dial := func(ctx context.Context, dst netip.AddrPort) (net.Conn, error) {
		return stack.DialContextTCPAddrPort(ctx, dst)
	}
	if len(c.ControlPlanes()) > 1 {
		client, err := source.KubernetesTLS(c)
		if err != nil {
			wg.Close()
			return ctx, nil, err
		}
		ready := apiReadiness(client, targets, dial)
		ctx = context.WithValue(ctx, readinessKey{}, ready)
		dial = routeAPI(c, ready, dial)
	}
	out, stop, err := listen(ctx, targets, dial)
	if err != nil {
		wg.Close()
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
	return out, func() { stop(); wg.Close() }, nil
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
			keyErr != nil || len(key) != 32 || c.ClientAddress(name) != peer.Address {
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

// Select returns a transport candidate, never proof of machine identity or
// membership. The caller must still authenticate the selected API over TLS.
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
	if port == 6443 {
		ready, ok := ctx.Value(readinessKey{}).(readiness)
		if !ok {
			return "", errTransport
		}
		return selectEndpoint(ctx, c, port, ready, true)
	}
	dial, ok := ctx.Value(directKey{}).(dialer)
	if !ok {
		return "", errTransport
	}
	return selectEndpoint(ctx, c, port, func(ctx context.Context, dst netip.AddrPort) bool {
		conn, err := dial(ctx, dst)
		if err != nil {
			return false
		}
		conn.Close()
		return true
	}, true)
}

type readiness func(context.Context, netip.AddrPort) bool
type readinessKey struct{}

func selectEndpoint(ctx context.Context, c intent.Config, port uint16, ready readiness, preferHub bool) (string, error) {
	t := c.Tunnel
	planes := c.ControlPlanes()
	wait, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	type probe struct {
		name string
		up   bool
	}
	results := make(chan probe, len(planes))
	pending := 0
	for _, name := range planes {
		ip, err := netip.ParseAddr(c.ClientAddress(name))
		if err != nil || t.Members[ip.String()].Endpoint == "" {
			continue
		}
		pending++
		go func() {
			results <- probe{name, ready(wait, netip.AddrPortFrom(ip, port))}
		}()
	}
	var candidate string
	for range pending {
		result := <-results
		if result.up {
			if !preferHub || result.name == t.Hub {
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
		return "", fmt.Errorf("control plane state unknown, no private API ready on TCP %d, verify the declared WireGuard endpoints and recovery access", port)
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
