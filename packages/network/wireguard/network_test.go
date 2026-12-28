package wireguard

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"io"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/theking90000/chomage/packages/network/topology"
)

func TestUserspaceNetwork(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	member := func(address string) (topology.Member, []byte) {
		key, err := ecdh.X25519().GenerateKey(rand.Reader)
		check(err)
		member := topology.Member{Address: address, PublicKey: base64.StdEncoding.EncodeToString(key.PublicKey().Bytes())}
		return member, base64.StdEncoding.AppendEncode(nil, key.Bytes())
	}
	view := func(local, remote topology.Member) topology.View {
		v := topology.View{Subnet: netip.MustParsePrefix("10.68.0.0/30"), Member: local}
		v.Topology.Address = local.Address + "/32"
		v.Topology.Peers = []topology.Peer{{
			PublicKey: remote.PublicKey, Endpoint: remote.Endpoint, AllowedIPs: []string{remote.Address + "/32"},
		}}
		return v
	}
	a, aKey := member("10.68.0.1")
	b, bKey := member("10.68.0.2")
	if n, err := Open(view(a, b), bKey); err == nil {
		n.Close()
		t.Fatal("accepted another member's key")
	}
	server, err := Open(view(b, a), bKey)
	check(err)
	defer server.Close()

	// Read the port allocated by WireGuard without racing to reserve a free port.
	state, err := server.device.IpcGet()
	check(err)
	_, rest, _ := strings.Cut(state, "listen_port=")
	port, _, _ := strings.Cut(rest, "\n")
	b.Endpoint = net.JoinHostPort("127.0.0.1", port)
	client, err := Open(view(a, b), aKey)
	check(err)
	defer client.Close()
	if c, err := client.DialUDP(ctx, netip.MustParseAddrPort("127.0.0.1:1234")); err == nil {
		c.Close()
		t.Fatal("accepted a destination outside the topology")
	}

	dst := netip.MustParseAddrPort("10.68.0.2:1234")
	listener, err := server.stack.ListenTCPAddrPort(dst)
	check(err)
	defer listener.Close()
	tcp, err := client.DialTCP(ctx, dst)
	check(err)
	defer tcp.Close()
	stop := context.AfterFunc(ctx, listener.Shutdown)
	accepted, err := listener.Accept()
	stop()
	check(err)
	defer accepted.Close()
	packet, err := server.stack.ListenUDPAddrPort(dst)
	check(err)
	defer packet.Close()
	udp, err := client.DialUDP(ctx, dst)
	check(err)
	defer udp.Close()
	transfer := func(from, to net.Conn) {
		t.Helper()
		check(from.SetDeadline(deadline))
		check(to.SetDeadline(deadline))
		_, err := from.Write([]byte("hello"))
		check(err)
		data := make([]byte, 5)
		if _, err := io.ReadFull(to, data); err != nil || string(data) != "hello" {
			t.Fatalf("read %q over %s: %v", data, from.LocalAddr().Network(), err)
		}
	}
	transfer(tcp, accepted)
	transfer(udp, packet)
}
