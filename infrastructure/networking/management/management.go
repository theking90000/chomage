// Package management connects platform clients to one private hub. WireGuard
// and its IP stack live inside this process. No host configuration, routes,
// DNS, administrator permissions or persistent key files are involved.
package management

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"syscall"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun/netstack"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/networking"
)

type KeySource interface {
	OperatorKey(intent.Config) ([]byte, error)
}

var errTransport = errors.New("cannot establish the private operator transport")

// Open binds a single authenticated operator and a single hub to this context.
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
	hub := t.Peers[t.Hub]
	peer, err := base64.StdEncoding.Strict().DecodeString(hub.PublicKey)
	local, e1 := netip.ParseAddr(t.Operator.Address)
	target, e2 := netip.ParseAddr(hub.Address)
	if err != nil || len(peer) != 32 || e1 != nil || e2 != nil || c.ClientAddress(t.Hub) != hub.Address {
		return ctx, nil, errTransport
	}
	tun, stack, err := netstack.CreateNetTUN([]netip.Addr{local}, nil, 1420)
	if err != nil {
		return ctx, nil, errTransport
	}
	wg := device.NewDevice(tun, conn.NewDefaultBind(), device.NewLogger(device.LogLevelSilent, ""))
	conf := fmt.Appendf(nil, "private_key=%x\npublic_key=%x\nendpoint=%s\nallowed_ip=%s/32\n", key, peer, t.Endpoint, target)
	defer clear(conf)
	if wg.IpcSetOperation(bytes.NewReader(conf)) != nil || wg.Up() != nil {
		wg.Close()
		return ctx, nil, errTransport
	}
	dial := func(ctx context.Context, dst netip.AddrPort) (net.Conn, error) {
		return stack.DialContextTCPAddrPort(ctx, dst)
	}
	out, stop, err := listen(ctx, target, dial)
	if err != nil {
		wg.Close()
		return ctx, nil, errTransport
	}
	out = context.WithValue(out, directKey{}, dialer(func(ctx context.Context, dst netip.AddrPort) (net.Conn, error) {
		if dst.Addr() != target || (dst.Port() != 50000 && dst.Port() != 6443) {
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
