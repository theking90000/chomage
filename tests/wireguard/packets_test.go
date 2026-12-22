// Package wireguard tests Chomage's rendered peer relationships with
// real WireGuard handshakes. Build separately to keep the test transport
// and its dependencies out of the bootstrap module.
package wireguard

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/theking90000/chomage/applications/networking/api"
	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/infrastructure/networking"
	"go.yaml.in/yaml/v3"
	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun/tuntest"
)

func topology(t *testing.T, extra ...string) (networking.Mesh, map[string][]byte) {
	t.Helper()
	m := networking.Mesh{
		Hub: "hub", Endpoint: netip.MustParseAddrPort("192.0.2.10:51820"),
		AdminCIDRs:     []netip.Prefix{netip.MustParsePrefix("203.0.113.8/32")},
		PodCIDRs:       []netip.Prefix{netip.MustParsePrefix("10.244.0.0/16")},
		TransportCIDRs: []netip.Prefix{netip.MustParsePrefix("198.51.100.40/32")},
		Nodes:          map[string]networking.Node{}, Members: networkplan.Topology{},
	}
	keys := map[string][]byte{}
	ip := netip.MustParseAddr("10.68.0.1")
	for _, name := range append([]string{"hub", "first", "second"}, extra...) {
		key := make([]byte, 32)
		rand.Read(key)
		keys[name] = key
		t.Cleanup(func() { clear(key) })
		public, err := networking.PublicKey(key)
		if err != nil {
			t.Fatal(err)
		}
		m.Nodes[name] = networking.Node{Link: "eth0", DHCP4: true, ControlPlane: name == m.Hub, PublicKey: public, Tunnel: ip}
		member := networkingapi.NetworkMember{Machine: name, Address: ip.String()}
		if name == m.Hub {
			member.Endpoint, member.Relay = m.Endpoint.String(), true
		}
		m.Members[member.Address] = member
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
	if m.Members[m.Nodes[name].Tunnel.String()].Endpoint != "" {
		fmt.Fprintf(&u, "listen_port=%d\n", wg.ListenPort)
	}
	for _, p := range wg.Peers {
		fmt.Fprintf(&u, "public_key=%x\n", decode(p.PublicKey))
		if p.Endpoint != "" {
			ep, err := netip.ParseAddrPort(p.Endpoint)
			if err != nil || p.Keepalive != "25s" {
				t.Fatal("bad egress")
			}
			fmt.Fprintf(&u, "endpoint=127.0.0.1:%d\npersistent_keepalive_interval=25\n", ep.Port())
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

func isolated(t *testing.T) {
	t.Helper()
	links, err := net.Interfaces()
	if err != nil || len(links) != 1 || links[0].Flags&net.FlagLoopback == 0 {
		t.Fatal("requires an isolated loopback namespace")
	}
}

func TestTunnelLoop(t *testing.T) {
	isolated(t)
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

// Resolve the loopback transport back to its fixture endpoint, retaining
// the real WireGuard public keys and installed allowed prefixes.
func livePeers(t *testing.T, m networking.Mesh, dev *device.Device) []networking.PeerStatus {
	t.Helper()
	raw, err := dev.IpcGet()
	if err != nil {
		t.Fatal("reading test interface")
	}
	var peers []networking.PeerStatus
	for line := range strings.SplitSeq(raw, "\n") {
		key, value, _ := strings.Cut(line, "=")
		switch key {
		case "public_key":
			data, err := hex.DecodeString(value)
			if err != nil {
				t.Fatal("invalid public key")
			}
			peers = append(peers, networking.PeerStatus{PublicKey: base64.StdEncoding.EncodeToString(data)})
		case "endpoint":
			ep := netip.MustParseAddrPort(value)
			for _, relay := range m.Members {
				if relay.Endpoint != "" && ep.Port() == netip.MustParseAddrPort(relay.Endpoint).Port() {
					peers[len(peers)-1].Endpoint = relay.Endpoint
				}
			}
		case "allowed_ip":
			p := &peers[len(peers)-1]
			p.AllowedIPs = append(p.AllowedIPs, value)
		case "persistent_keepalive_interval":
			peers[len(peers)-1].PersistentKeepaliveInterval = value + "s"
		}
	}
	return peers
}

func TestRelayFailover(t *testing.T) {
	isolated(t)
	m, keys := topology(t, "backup", "laptop", "third", "fourth")
	// The laptop has a valid grant but no running WireGuard device.
	laptop := m.Nodes["laptop"]
	delete(m.Nodes, "laptop")
	sleeping := laptop.Tunnel.String()
	m.External = map[string]string{sleeping: laptop.PublicKey}
	m.Members = networkplan.Topology{sleeping: {Address: sleeping}}
	tun := &networkplan.ResolvedNetwork{Hub: m.Hub, Endpoint: m.Endpoint.String(), Members: m.Members, External: m.External, Peers: map[string]networkplan.WireGuardPeer{}}
	for name, n := range m.Nodes {
		ip := n.Tunnel.String()
		endpoint := map[string]string{"hub": m.Endpoint.String(), "backup": "192.0.2.11:51821"}[name]
		m.Members[ip] = networkingapi.NetworkMember{Address: ip, Machine: name, Endpoint: endpoint, Relay: endpoint != ""}
		tun.Peers[name] = networkplan.WireGuardPeer{PublicKey: n.PublicKey, Address: ip}
	}
	host := map[string]*tuntest.ChannelTUN{}
	peer := map[string]*device.Device{}
	workers := []string{"first", "second", "third", "fourth"}
	for _, name := range append([]string{"hub", "backup"}, workers...) {
		host[name], peer[name] = start(t, m, name, keys[name])
	}
	ping := func(a, b string) []byte { return tuntest.Ping(m.Nodes[b].Tunnel, m.Nodes[a].Tunnel) }
	hop := func(a, b string, p []byte) {
		t.Helper()
		select {
		case host[a].Outbound <- p:
		case <-time.After(time.Second):
			t.Fatal("send timeout", a)
		}
		select {
		case got := <-host[b].Inbound:
			if !bytes.Equal(got, p) {
				t.Fatal("unexpected packet", a, b)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("delivery timeout", a, b)
		}
	}
	direct := func() {
		for _, w := range workers {
			for _, r := range []string{"hub", "backup"} {
				hop(w, r, ping(w, r))
				hop(r, w, ping(r, w))
			}
		}
	}
	relays := m.Members.Relays()
	trial := func(minute int64, primaryUp bool, wantDelivered int) string {
		t.Helper()
		// Check direct traffic and read the actual next hops and exact grants.
		direct()
		via := map[string]string{}
		for _, w := range workers {
			active, err := networking.ActiveRelay(tun, w, livePeers(t, m, peer[w]))
			if err != nil {
				t.Fatal("invalid WireGuard layout", w, err)
			}
			via[w] = active
		}
		var traffic networking.RelayTraffic
		delivered := 0
		for _, src := range workers {
			relay := m.Members[via[src]].Machine
			err := traffic.Probe(m.Members, tun.Peers[src].Address, via[src], func(ip string) (bool, error) {
				if ip == sleeping {
					hop(src, relay, tuntest.Ping(laptop.Tunnel, m.Nodes[src].Tunnel))
					return false, nil
				}
				dst := m.Members[ip].Machine
				p := ping(src, dst)
				hop(src, relay, p)
				if relay == "hub" && !primaryUp {
					return false, nil // primary drops transit traffic
				}
				if via[src] != via[dst] {
					// Forward normally. The receiver only accepts this source
					// through its own selected relay.
					select {
					case host[relay].Outbound <- p:
					case <-time.After(time.Second):
						t.Fatal("forwarding timeout", relay)
					}
					select {
					case <-host[dst].Inbound:
						t.Fatal("accepted a source through the wrong relay", src, dst)
					case <-time.After(50 * time.Millisecond):
					}
					return false, nil
				}
				hop(relay, dst, p)
				delivered++
				return true, nil
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		if delivered != wantDelivered {
			t.Fatalf("minute %d delivered %d directions, want %d", minute, delivered, wantDelivered)
		}
		next, status, err := traffic.Trial(relays, time.Unix(minute*60, 0), func(string) (bool, error) { return true, nil })
		if err != nil || !strings.Contains(status, sleeping) || delivered > 0 && !strings.Contains(status, "partial") {
			t.Fatal("missing peer not reported", status, err)
		}
		return next
	}
	move := func(w, next string) {
		t.Helper()
		links, err := m.Members.LinksVia(tun.Peers[w].Address, next)
		if err != nil {
			t.Fatal(err)
		}
		for _, link := range links {
			if link.Peer.Address == next {
				key, _ := base64.StdEncoding.DecodeString(tun.Peers[link.Peer.Machine].PublicKey)
				u := fmt.Sprintf("public_key=%x\nreplace_allowed_ips=true\n", key)
				for _, prefix := range link.AllowedIPs {
					u += "allowed_ip=" + prefix + "\n"
				}
				if peer[w].IpcSet(u) != nil {
					t.Fatal("failed to move indirect routes")
				}
			}
		}
	}
	if trial(0, true, 12) != "" {
		t.Fatal("unrelated laptop changed a healthy route")
	}
	next := trial(1, false, 0)
	if next != relays[1] {
		t.Fatal("no backup trial")
	}
	// The watcher stops halfway through the switch. The primary recovers
	// before restart. Only the two pairs on matching relays can communicate.
	for _, w := range workers[:2] {
		move(w, next)
	}
	common := trial(2, true, 4)
	if common != relays[0] {
		t.Fatal("no common relay selected after restart", common)
	}
	for _, w := range workers[:2] {
		move(w, common)
	}
	if trial(3, true, 12) != "" || trial(4, true, 12) != "" {
		t.Fatal("another change after recovering all four workers")
	}
	// Repeat the failure without interruption and leave the laptop asleep.
	next = trial(5, false, 0)
	if next != relays[1] {
		t.Fatal("no backup trial")
	}
	for _, w := range workers {
		move(w, next)
	}
	if trial(6, false, 12) != "" {
		t.Fatal("working backup displaced by the sleeping laptop")
	}
	for _, w := range workers {
		got := livePeers(t, m, peer[w])
		if networking.CheckPeers(tun, w, got) != nil {
			t.Fatal("normal reconciliation rejected the backup")
		}
		got[0].AllowedIPs = append(got[0].AllowedIPs, "0.0.0.0/0")
		if networking.CheckPeers(tun, w, got) == nil {
			t.Fatal("accepted expanded access")
		}
	}
	// The original relay remains reachable. The window would prefer it
	// on every even minute. Verify packets, direct peers and grants each time.
	for minute := int64(7); minute <= 10; minute++ {
		if trial(minute, true, 12) != "" {
			t.Fatal("unexpected failback", minute)
		}
		for _, w := range workers {
			active, err := networking.ActiveRelay(tun, w, livePeers(t, m, peer[w]))
			if err != nil || active != next {
				t.Fatal("relay, direct routes or grants changed", w, err)
			}
		}
	}
}
