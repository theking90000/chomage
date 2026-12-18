// Package wireguard tests Chomage's rendered peer relationships with
// real WireGuard handshakes. Build separately to keep the test transport
// and its dependencies out of the bootstrap module.
package wireguard

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/theking90000/chomage/infrastructure/networking"
	"go.yaml.in/yaml/v3"
	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun/tuntest"
)

func topology(t *testing.T) (networking.Mesh, map[string][]byte) {
	t.Helper()
	m := networking.Mesh{
		Hub: "hub", Endpoint: netip.MustParseAddrPort("192.0.2.10:51820"),
		AdminCIDRs:     []netip.Prefix{netip.MustParsePrefix("203.0.113.8/32")},
		PodCIDRs:       []netip.Prefix{netip.MustParsePrefix("10.244.0.0/16")},
		TransportCIDRs: []netip.Prefix{netip.MustParsePrefix("198.51.100.40/32")},
		Nodes:          map[string]networking.Node{},
	}
	keys := map[string][]byte{}
	ip := netip.MustParseAddr("10.68.0.1")
	for _, name := range []string{"hub", "first", "second"} {
		key := make([]byte, 32)
		rand.Read(key)
		keys[name] = key
		t.Cleanup(func() { clear(key) })
		public, err := networking.PublicKey(key)
		if err != nil {
			t.Fatal(err)
		}
		m.Nodes[name] = networking.Node{Link: "eth0", DHCP4: true, ControlPlane: name == m.Hub, PublicKey: public, Tunnel: ip}
		ip = ip.Next()
	}
	return m, keys
}

type wireguardConfig struct {
	Kind       string
	PrivateKey string `yaml:"privateKey"`
	ListenPort uint16 `yaml:"listenPort"`
	Peers      []struct {
		PublicKey  string `yaml:"publicKey"`
		Endpoint   string
		Keepalive  string   `yaml:"persistentKeepaliveInterval"`
		AllowedIPs []string `yaml:"allowedIPs"`
	}
}

func config(t *testing.T, m networking.Mesh, name string, key []byte) wireguardConfig {
	t.Helper()
	patch, err := m.Render(name, key)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(patch)
	d := yaml.NewDecoder(bytes.NewReader(patch))
	for {
		var doc wireguardConfig
		if d.Decode(&doc) != nil {
			t.Fatal("missing or malformed WireGuard document")
		}
		if doc.Kind == "WireguardConfig" {
			return doc
		}
	}
}

// Read only the port. Never log the full UAPI response, which contains keys.
func port(t *testing.T, dev *device.Device) string {
	t.Helper()
	state, err := dev.IpcGet()
	if err == nil {
		for line := range strings.SplitSeq(state, "\n") {
			if n, ok := strings.CutPrefix(line, "listen_port="); ok && n != "" && n != "0" {
				return n
			}
		}
	}
	t.Fatal("missing WireGuard listen port")
	return ""
}

func start(t *testing.T, m networking.Mesh, name string, key []byte) (*tuntest.ChannelTUN, *device.Device) {
	t.Helper()
	decode := func(s string) []byte {
		data, err := base64.StdEncoding.DecodeString(s)
		if err != nil || len(data) != 32 {
			t.Fatal("bad rendered key")
		}
		return data
	}
	wg := config(t, m, name, key)
	tun := tuntest.NewChannelTUN()
	dev := device.NewDevice(tun.TUN(), conn.NewDefaultBind(), device.NewLogger(device.LogLevelSilent, ""))
	t.Cleanup(dev.Close)

	var u strings.Builder
	fmt.Fprintf(&u, "private_key=%x\n", decode(wg.PrivateKey))
	// Ephemeral UDP ports on the worker side stand in for NAT source ports.
	if name == m.Hub {
		fmt.Fprintf(&u, "listen_port=%d\n", wg.ListenPort)
	}
	for _, p := range wg.Peers {
		fmt.Fprintf(&u, "public_key=%x\n", decode(p.PublicKey))
		if p.Endpoint != "" {
			if p.Endpoint != m.Endpoint.String() || p.Keepalive != "25s" {
				t.Fatal("bad egress")
			}
			fmt.Fprintf(&u, "endpoint=127.0.0.1:%d\npersistent_keepalive_interval=25\n", m.Endpoint.Port())
		}
		for _, cidr := range p.AllowedIPs {
			fmt.Fprintf(&u, "allowed_ip=%s\n", cidr)
		}
	}
	if dev.IpcSet(u.String()) != nil || dev.Up() != nil {
		t.Fatal("WireGuard setup failed for", name)
	}
	return tun, dev
}

func rebind(t *testing.T, dev *device.Device) {
	t.Helper()
	before := port(t, dev)
	// Ask the OS for another ephemeral port. The same port can be reused.
	for range 4 {
		if dev.IpcSet("listen_port=0\n") != nil {
			t.Fatal("UDP rebind failed")
		}
		if port(t, dev) != before {
			return
		}
	}
	t.Fatal("the socket kept its original port")
}

func TestTunnelLoop(t *testing.T) {
	links, err := net.Interfaces()
	if err != nil || len(links) != 1 || links[0].Flags&net.FlagLoopback == 0 {
		t.Fatal("requires an isolated loopback namespace")
	}
	m, keys := topology(t)
	host := map[string]*tuntest.ChannelTUN{}
	peer := map[string]*device.Device{}
	for _, name := range []string{"hub", "first", "second"} {
		host[name], peer[name] = start(t, m, name, keys[name])
	}
	hop := func(a, b string, p []byte) {
		t.Helper()
		select {
		case host[a].Outbound <- p:
		case <-time.After(2 * time.Second):
			t.Fatal("send timeout", a)
		}
		select {
		case got := <-host[b].Inbound:
			if !bytes.Equal(got, p) {
				t.Fatal("unexpected packet", a, b)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("delivery timeout", a, b)
		}
	}
	ping := func(a, b string) []byte { return tuntest.Ping(m.Nodes[b].Tunnel, m.Nodes[a].Tunnel) }
	for _, w := range []string{"first", "second"} {
		hop(w, "hub", ping(w, "hub"))
		hop("hub", w, ping("hub", w))
	}
	t.Log("Bidirectional packets passed through two independent WireGuard sessions.")
	// This simulates the hub's IPv4 forwarding. Each hop is real WireGuard.
	relay := func(a, b string) {
		p := ping(a, b)
		hop(a, "hub", p)
		hop("hub", b, p)
	}
	relay("first", "second")
	relay("second", "first")
	t.Log("Worker packets passed through a userspace relay at the hub.")
	rebind(t, peer["first"])
	hop("first", "hub", ping("first", "hub"))
	hop("hub", "first", ping("hub", "first"))
	t.Log("Delivery resumed after changing the worker UDP source port.")
	// Confirm source binding. A successful subsequent ping is the positive control.
	select {
	case host["first"].Outbound <- ping("second", "hub"):
	case <-time.After(time.Second):
		t.Fatal("send timeout")
	}
	hop("first", "hub", ping("first", "hub"))
	select {
	case <-host["hub"].Inbound:
		t.Fatal("unexpected extra packet")
	case <-time.After(100 * time.Millisecond):
	}
	t.Log("The hub accepted only the assigned private source per peer.")
}
