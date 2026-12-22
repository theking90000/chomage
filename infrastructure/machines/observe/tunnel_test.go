package observe

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/infrastructure/networking"
)

const (
	observedLinks     = "get links --output json"
	observedAddresses = "get AddressStatuses.net.talos.dev --output json"
	observedRoutes    = "get RouteStatuses.net.talos.dev --output json"
	observedListeners = "get EtcdSpecs.etcd.talos.dev --output json"
)

func tunnelReady(t *testing.T) (instance.Config, *fake) {
	t.Helper()
	c, f := newFake(t)
	key, err := networking.PublicKey(bytes.Repeat([]byte{0x42}, 32))
	if err != nil {
		t.Fatal(err)
	}
	network := networkplan.ResolvedNetwork{Name: "backbone", Endpoint: "203.0.113.31:51820", Subnet: "10.68.0.0/24", Hub: "beacon"}
	network.Peers = map[string]networkplan.WireGuardPeer{"beacon": {Address: "10.68.0.1", PublicKey: key}}
	network.Operator = testOperator(t)
	network.Members = networkplan.Topology{
		hubNodeIP: {Address: hubNodeIP, Machine: "beacon", Endpoint: network.Endpoint, Relay: true},
	}
	c.Tunnel = &network
	c.GitOps = &coreapi.GitOps{Repository: "ssh://git@git.example.org/group/platform.git", Branch: "main"}
	if err = c.Validate(); err != nil {
		t.Fatal(err)
	}
	f.ts[observedRoutes] = routeTranscript(c, "beacon", hubNodeIP)
	res := func(id, spec string) string {
		return fmt.Sprintf(`{"node":"192.0.2.10","metadata":{"id":%q},"spec":%s}`+"\n", id, spec)
	}
	f.ts[observedLinks] = res("ens3", `{"hardwareAddr":"02:00:00:00:00:10","operationalState":"up","index":2}`) + res("wg0", `{"index":7,"type":"nohdr","kind":"wireguard","mtu":1420,"flags":"UP,POINTTOPOINT,RUNNING,NOARP,LOWER_UP","operationalState":"unknown","linkState":false,"wireguard":{"publicKey":"`+key+`","listenPort":51820,"firewallMark":0,"peers":[{"publicKey":"`+network.Operator.PublicKey+`","allowedIPs":["10.68.0.254/32"],"persistentKeepaliveInterval":"0s"}]}}`)
	f.ts[observedAddresses] = res("ens3/192.0.2.10/24", `{"address":"192.0.2.10/24","linkName":"ens3"}`) + res("wg0/10.68.0.1/32", `{"address":"10.68.0.1/32","linkName":"wg0","linkIndex":7,"family":"inet4","scope":"global","flags":"permanent"}`)
	f.ts[observedListeners] = res("etcd", `{"name":"talos-alpha","advertisedAddresses":["10.68.0.1"],"listenPeerAddresses":["10.68.0.1"],"listenClientAddresses":["127.0.0.1","10.68.0.1"],"extraArgs":{}}`)
	f.ts["etcd members"] = strings.ReplaceAll(f.ts["etcd members"], "https://192.0.2.10", "https://10.68.0.1")
	f.ks[nodesPath] = strings.Replace(f.ks[nodesPath], `"allocatable"`, `"addresses":[{"type":"InternalIP","address":"10.68.0.1"}],"allocatable"`, 1)
	f.clientTarget(hubNodeIP)
	return c, f
}

func testOperator(t *testing.T) *networkplan.WireGuardPeer {
	t.Helper()
	key, err := networking.PublicKey(bytes.Repeat([]byte{0x73}, 32))
	mustMember(t, err)
	return &networkplan.WireGuardPeer{PublicKey: key, Address: "10.68.0.254"}
}

func (f *fake) clientTarget(target string) {
	for kind, raw := range f.ts {
		if kind == "etcd members" {
			f.ts[kind] = strings.Replace(raw, "\n"+f.target+" ", "\n"+target+" ", 1)
		} else {
			f.ts[kind] = strings.ReplaceAll(raw, `"node":"`+f.target+`"`, `"node":"`+target+`"`)
		}
	}
	f.target = target
}

func TestDiscoveryRequiresVerifiedProxyBeforeSpokes(t *testing.T) {
	_, c := memberViews(t, memberIntent(t, instance.Prepared))
	f := memberTranscript(t, c)
	const identity = "get systeminformation --output json"
	hub := f.talosData[hubNodeIP]
	valid := hub[identity]
	hub[identity] = ""
	d := discover(t.Context(), f, c)
	if len(f.calls) != 1 || f.calls[0] != hubNodeIP+" "+identity || len(d.State.Machines) != 1 {
		t.Fatal("probed a spoke through an unverified hub", f.calls)
	}

	hub[identity] = valid
	_, base := newFake(t)
	for path, body := range base.ks {
		if strings.HasPrefix(path, "/apis/") {
			f.kubeData[path] = body
		}
	}
	f.talosData[eastIP][identity] = ""
	d = discover(t.Context(), f, c)
	if d.State.Machines["east"].Phase != reconcile.Unreachable || d.State.Machines["west"].Phase != reconcile.Installed || len(d.Issues) == 0 {
		t.Fatal("lost independent evidence after a spoke failed", d.Issues)
	}
}

func TestOperatorEvidenceBelongsOnlyToHub(t *testing.T) {
	c, f := tunnelReady(t)
	op := c.Tunnel.Operator
	f.ts[observedRoutes] = strings.Replace(f.ts[observedRoutes], peerRoute(hubNodeIP, hubNodeIP, op.Address), "", 1)
	if d := discover(t.Context(), f, c); reconcile.Compare(c, d.State).Converged() {
		t.Fatal("missing operator route")
	}
	f.ts[observedRoutes] = routeTranscript(c, "beacon", hubNodeIP)
	d := discover(t.Context(), f, c)
	if len(d.Issues) != 0 || !reconcile.Compare(c, d.State).Converged() || len(d.State.Machines) != 1 {
		t.Fatal("hub with an enrolled operator", d.Issues)
	}
	ev := d.State.Machines["beacon"].Tunnel
	if ev == nil || ev.OperatorKey != op.PublicKey || ev.OperatorAddress != op.Address || ev.PeerCount != 1 {
		t.Fatal("missing independent operator evidence")
	}
	replaceMember(t, f.ts, observedLinks, op.PublicKey, "invalid")
	if d := discover(t.Context(), f, c); reconcile.Compare(c, d.State).Converged() {
		t.Fatal("unapproved operator accepted")
	}
}

func TestTunnelNeedsIndependentNodeEvidence(t *testing.T) {
	c, f := tunnelReady(t)
	result := discover(t.Context(), f, c)
	if p := reconcile.Compare(c, result.State); len(result.Issues) > 0 || !p.Converged() {
		t.Fatal(p, result.Issues)
	}
	m := result.State.Machines["beacon"]
	if m.Tunnel == nil || m.Tunnel.Address != m.Tunnel.InternalIP || m.Tunnel.ListenPort != 51820 {
		t.Fatal("incomplete tunnel evidence")
	}
	m.Tunnel = nil
	result.State.Machines["beacon"] = m
	if reconcile.Compare(c, result.State).Converged() {
		t.Fatal("unobserved tunnel accepted offline")
	}
	for _, tc := range [][3]string{
		{observedLinks, `"peers":[`, `"Peers":[{"publicKey":"other"}],"peers":[`},
		{observedAddresses, `"linkName":"wg0"`, `"LinkName":"ens3","linkName":"wg0"`},
		{observedLinks, `"node":"10.68.0.1"`, `"node":"192.0.2.10","node":"10.68.0.1"`},
		{observedLinks, "51820", "51821"}, {observedLinks, "1420", "1380"}, {observedLinks, "LOWER_UP", "DORMANT"},
		{observedLinks, `"peers":[`, `"peers":[{},`}, {observedLinks, `"publicKey"`, `"privateKey"`},
		{observedAddresses, "wg0/10.68.0.1/32", "wg0/10.68.0.1/24"}, {observedAddresses, "ens3/192", "eth0/192"},
		{observedListeners, "127.0.0.1", "0.0.0.0"}, {observedListeners, "10.68.0.1", "192.0.2.10"},
		{"etcd members", "https://10.68.0.1", "https://192.0.2.10"},
		{nodesPath, "10.68.0.1", "192.0.2.10"}, {nodesPath, "InternalIP", "ExternalIP"},
		{nodesPath, `"addresses":[`, `"addresses":[{"type":"InternalIP","address":"10.68.0.1"},`},
	} {
		c, f := tunnelReady(t)
		data := f.ts
		if strings.HasPrefix(tc[0], "/") {
			data = f.ks
		}
		original := data[tc[0]]
		data[tc[0]] = strings.Replace(original, tc[1], tc[2], 1)
		if data[tc[0]] == original {
			t.Fatal("fixture", tc)
		}
		d := discover(t.Context(), f, c)
		if reconcile.Compare(c, d.State).Converged() {
			t.Fatal("accepted drift", tc)
		}
	}
}
