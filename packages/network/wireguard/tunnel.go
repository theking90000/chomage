package wireguard

import (
	"context"
	"errors"
	"net"
	"net/netip"

	"github.com/theking90000/chomage/packages/network/topology"
	"golang.zx2c4.com/wireguard/conn"
)

// TunnelMTU reserves space for the outer WireGuard encapsulation.
const TunnelMTU = 1340

// Tunnel carries an independent single-peer WireGuard connection inside n.
// Only the connected outer socket carries packets. The relay never terminates
// the inner session. Close the returned network before closing n.
func (n *Network) Tunnel(ctx context.Context, view topology.View, key []byte) (*Network, error) {
	if len(view.Topology.Peers) != 1 || view.Endpoint != "" {
		return nil, errors.New("expected one outbound tunnel peer")
	}
	dst, err := netip.ParseAddrPort(view.Topology.Peers[0].Endpoint)
	if err != nil {
		return nil, err
	}
	ep, err := conn.NewDefaultBind().ParseEndpoint(dst.String())
	if err != nil {
		return nil, err
	}
	b := &tunnelBind{outer: n, ctx: ctx, dst: dst, ep: ep}
	return open(view, key, b)
}

type tunnelBind struct {
	outer  *Network
	ctx    context.Context
	dst    netip.AddrPort
	ep     conn.Endpoint
	socket net.Conn
}

func (b *tunnelBind) ParseEndpoint(s string) (conn.Endpoint, error) {
	if s != b.dst.String() {
		return nil, errors.New("unexpected tunnel destination")
	}
	return b.ep, nil
}
func (b *tunnelBind) BatchSize() int       { return 1 }
func (b *tunnelBind) SetMark(uint32) error { return nil }
func (b *tunnelBind) Close() error {
	if b.socket == nil {
		return nil
	}
	return b.socket.Close()
}
func (b *tunnelBind) Open(port uint16) ([]conn.ReceiveFunc, uint16, error) {
	if port != 0 {
		return nil, 0, errors.New("unexpected tunnel listen port")
	}
	c, err := b.outer.DialUDP(b.ctx, b.dst)
	if err != nil {
		return nil, 0, err
	}
	b.socket = c
	receive := func(packets [][]byte, sizes []int, eps []conn.Endpoint) (int, error) {
		n, err := c.Read(packets[0])
		if err != nil {
			return 0, net.ErrClosed
		}
		sizes[0], eps[0] = n, b.ep
		return 1, nil
	}
	return []conn.ReceiveFunc{receive}, uint16(c.LocalAddr().(*net.UDPAddr).Port), nil
}
func (b *tunnelBind) Send(bufs [][]byte, _ conn.Endpoint) error {
	for _, buf := range bufs {
		if _, err := b.socket.Write(buf); err != nil {
			return err
		}
	}
	return nil
}
