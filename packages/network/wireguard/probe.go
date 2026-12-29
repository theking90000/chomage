package wireguard

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"net/netip"
	"time"

	"github.com/theking90000/chomage/packages/network/topology"
)

// ProbePair proves bidirectional UDP forwarding before either disposable
// device is handed to another host. Neither device touches the OS routes.
func ProbePair(ctx context.Context, a, b topology.View, ak, bk []byte, port uint16) error {
	first, err := Open(a, ak)
	if err != nil {
		return err
	}
	defer first.Close()
	second, err := Open(b, bk)
	if err != nil {
		return err
	}
	defer second.Close()
	dst := netip.AddrPortFrom(netip.MustParseAddr(b.Address), port)
	src := netip.AddrPortFrom(netip.MustParseAddr(a.Address), port)
	if port == 0 || !first.routes[dst.Addr()] || !second.routes[src.Addr()] {
		return errors.New("missing probe route")
	}
	left, err := first.stack.DialUDPAddrPort(src, dst)
	if err != nil {
		return err
	}
	defer left.Close()
	right, err := second.stack.DialUDPAddrPort(dst, src)
	if err != nil {
		return err
	}
	defer right.Close()
	var ping, pong, buf [32]byte
	rand.Read(ping[:])
	rand.Read(pong[:])
	// Both NAT mappings must be established before the first packet can arrive.
	for ctx.Err() == nil {
		deadline := time.Now().Add(time.Second)
		if err := left.SetDeadline(deadline); err != nil {
			return err
		}
		if err := right.SetDeadline(deadline); err != nil {
			return err
		}
		if _, err := left.Write(ping[:]); err != nil {
			return err
		}
		if _, err := right.Write(pong[:]); err != nil {
			return err
		}
		if n, e := left.Read(buf[:]); e != nil || n != len(buf) || !bytes.Equal(buf[:], pong[:]) {
			continue
		}
		if n, e := right.Read(buf[:]); e == nil && n == len(buf) && bytes.Equal(buf[:], ping[:]) {
			return nil
		}
	}
	return ctx.Err()
}
