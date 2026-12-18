package observe

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/infrastructure/networking"
)

const (
	observedLinks     = "get links --output json"
	observedAddresses = "get AddressStatuses.net.talos.dev --output json"
	observedRoutes    = "get RouteStatuses.net.talos.dev --output json"
	observedListeners = "get EtcdSpecs.etcd.talos.dev --output json"
)

func tunnelReady(t *testing.T) (intent.Config, *fake) {
	t.Helper()
	c, f := newFake(t)
	key, err := networking.PublicKey(bytes.Repeat([]byte{0x42}, 32))
	if err != nil {
		t.Fatal(err)
	}
	network := intent.Tunnel{Name: "backbone", Endpoint: "203.0.113.31:51820", Subnet: "10.68.0.0/24", Hub: "beacon"}
	c.Tunnel, err = network.WithPeer("beacon", key, "")
	if err != nil {
		t.Fatal(err)
	}
	c.GitOps = &intent.GitOps{Repository: "ssh://git@git.example.org/group/platform.git", Branch: "main", SyncNamespace: "sync", WorkloadNamespace: "apps"}
	if err = c.Validate(); err != nil {
		t.Fatal(err)
	}
	f.ts[observedRoutes] = routeTranscript(c, "beacon", hubIP)
	res := func(id, spec string) string {
		return fmt.Sprintf(`{"node":"192.0.2.10","metadata":{"id":%q},"spec":%s}`+"\n", id, spec)
	}
	f.ts[observedLinks] = res("ens3", `{"hardwareAddr":"02:00:00:00:00:10","operationalState":"up","index":2}`) + res("wg0", `{"index":7,"type":"nohdr","kind":"wireguard","mtu":1420,"flags":"UP,POINTTOPOINT,RUNNING,NOARP,LOWER_UP","operationalState":"unknown","linkState":false,"wireguard":{"publicKey":"`+key+`","listenPort":51820,"firewallMark":0,"peers":[]}}`)
	f.ts[observedAddresses] = res("ens3/192.0.2.10/24", `{"address":"192.0.2.10/24","linkName":"ens3"}`) + res("wg0/10.68.0.1/32", `{"address":"10.68.0.1/32","linkName":"wg0","linkIndex":7,"family":"inet4","scope":"global","flags":"permanent"}`)
	f.ts[observedListeners] = res("etcd", `{"name":"talos-alpha","advertisedAddresses":["10.68.0.1"],"listenPeerAddresses":["10.68.0.1"],"listenClientAddresses":["127.0.0.1","10.68.0.1"],"extraArgs":{}}`)
	f.ts["etcd members"] = strings.ReplaceAll(f.ts["etcd members"], "https://192.0.2.10", "https://10.68.0.1")
	f.ks["/api/v1/nodes"] = strings.Replace(f.ks["/api/v1/nodes"], `"allocatable"`, `"addresses":[{"type":"InternalIP","address":"10.68.0.1"}],"allocatable"`, 1)
	return c, f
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
		{observedLinks, "51820", "51821"}, {observedLinks, "1420", "1380"}, {observedLinks, "LOWER_UP", "DORMANT"},
		{observedLinks, `"peers":[]`, `"peers":[{}]`}, {observedLinks, `"publicKey"`, `"privateKey"`},
		{observedAddresses, "wg0/10.68.0.1/32", "wg0/10.68.0.1/24"}, {observedAddresses, "ens3/192", "eth0/192"},
		{observedListeners, "127.0.0.1", "0.0.0.0"}, {observedListeners, "10.68.0.1", "192.0.2.10"},
		{"etcd members", "https://10.68.0.1", "https://192.0.2.10"},
		{"/api/v1/nodes", "10.68.0.1", "192.0.2.10"}, {"/api/v1/nodes", "InternalIP", "ExternalIP"},
		{"/api/v1/nodes", `"addresses":[`, `"addresses":[{"type":"InternalIP","address":"10.68.0.1"},`},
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
