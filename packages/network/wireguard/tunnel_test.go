package wireguard

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun/tuntest"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"

	"github.com/theking90000/chomage/packages/network/topology"
)

// Forward real WireGuard packets between two outbound-only peers, then
// exercise an independent end-to-end TCP session across that transport.
func TestRelayedTunnel(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	key := func() wgtypes.Key { k, err := wgtypes.GeneratePrivateKey(); check(err); return k }
	r, a, b, x, y := key(), key(), key(), key(), key()
	link := tuntest.NewChannelTUN()
	relay := device.NewDevice(link.TUN(), conn.NewDefaultBind(), device.NewLogger(device.LogLevelSilent, ""))
	defer relay.Close()
	check(relay.SetPrivateKey(device.NoisePrivateKey(r)))
	check(relay.IpcSet(fmt.Sprintf("public_key=%x\nallowed_ip=10.1.0.5/32\npublic_key=%x\nallowed_ip=10.1.0.6/32\n", [32]byte(a.PublicKey()), [32]byte(b.PublicKey()))))
	check(relay.Up())
	go func() {
		for packet := range link.Inbound {
			select {
			case link.Outbound <- packet:
			case <-ctx.Done():
				return
			}
		}
	}()
	port := func(d *device.Device) string {
		state, err := d.IpcGet()
		check(err)
		_, s, _ := strings.Cut(state, "listen_port=")
		p, _, _ := strings.Cut(s, "\n")
		return "127.0.0.1:" + p
	}
	view := func(priv, peer wgtypes.Key, local, remote, ep string) topology.View {
		return topology.View{Subnet: netip.MustParsePrefix("10.1.0.0/29"), Member: topology.Member{Address: local, PublicKey: priv.PublicKey().String()},
			Topology: topology.Topology{Address: local + "/32", Peers: []topology.Peer{{PublicKey: peer.PublicKey().String(), AllowedIPs: []string{remote + "/32"}, Endpoint: ep}}}}
	}
	left := view(a, r, "10.1.0.5", "10.1.0.6", port(relay))
	right := view(b, r, "10.1.0.6", "10.1.0.5", port(relay))

	first, err := Open(left, []byte(a.String()))
	check(err)
	defer first.Close()
	second, err := Open(right, []byte(b.String()))
	check(err)
	defer second.Close()
	guest := view(y, x, "169.254.253.2", "169.254.253.1", "")
	guest.Subnet = netip.MustParsePrefix("169.254.253.0/30")
	server, err := Open(guest, []byte(y.String()))
	check(err)
	defer server.Close()
	// Stand in for the guest kernel delivering wg0 UDP to the wg1 listener.
	endpoint := netip.MustParseAddrPort("10.1.0.6:51821")
	udp, err := second.stack.ListenUDPAddrPort(endpoint)
	check(err)
	defer udp.Close()
	bridge, err := net.Dial("udp4", port(server.device))
	check(err)
	defer bridge.Close()
	_, err = udp.WriteTo([]byte{0}, net.UDPAddrFromAddrPort(netip.MustParseAddrPort("10.1.0.5:51821")))
	check(err)
	go func() {
		buf := make([]byte, 2048)
		n, addr, e := udp.ReadFrom(buf)
		if e != nil {
			return
		}
		go func() {
			data := make([]byte, 2048)
			for {
				size, e := bridge.Read(data)
				if e != nil {
					return
				}
				udp.WriteTo(data[:size], addr)
			}
		}()
		for e == nil {
			bridge.Write(buf[:n])
			n, _, e = udp.ReadFrom(buf)
		}
	}()
	workstation := view(x, y, "169.254.253.1", "169.254.253.2", endpoint.String())
	workstation.Subnet = guest.Subnet
	inner, err := first.Tunnel(ctx, workstation, []byte(x.String()))
	check(err)
	defer inner.Close()
	dst := netip.MustParseAddrPort("169.254.253.2:50000")
	listener, err := server.stack.ListenTCPAddrPort(dst)
	check(err)
	defer listener.Close()
	c, err := inner.DialTCP(ctx, dst)
	check(err)
	defer c.Close()
	stop := context.AfterFunc(ctx, listener.Shutdown)
	defer stop()
	accepted, err := listener.Accept()
	check(err)
	defer accepted.Close()
	deadline, _ := ctx.Deadline()
	check(c.SetDeadline(deadline))
	check(accepted.SetDeadline(deadline))
	const msg = "maintenance"
	_, err = c.Write([]byte(msg))
	check(err)
	buf := make([]byte, len(msg))
	_, err = io.ReadFull(accepted, buf)
	check(err)
	if string(buf) != msg {
		t.Fatal("unexpected tunneled payload")
	}
}
