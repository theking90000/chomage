package commission

import (
	"bytes"
	"errors"
	"maps"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/api"
	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/networking"
)

// Keep all three addresses distinct. The enrollment resource name "first"
// also differs from the node hostname "example".
const nodeIP = "10.68.0.1"

func withTunnel(t *testing.T, c instance.Config) instance.Config {
	t.Helper()
	key, err := networking.PublicKey(bytes.Repeat([]byte{0x42}, 32))
	must(t, err)
	network := networkplan.ResolvedNetwork{Name: "backbone", Hub: "first", Endpoint: "203.0.113.8:51920", Subnet: "10.68.0.0/24"}
	network.Peers = map[string]networkplan.WireGuardPeer{"first": {Address: "10.68.0.1", PublicKey: key}}
	op, err := networking.PublicKey(bytes.Repeat([]byte{0x73}, 32))
	must(t, err)
	network.Operator = &networkplan.WireGuardPeer{PublicKey: op, Address: "10.68.0.254"}
	network.Members = networkplan.Topology{
		nodeIP:      {Address: nodeIP, Machine: "first", Endpoint: network.Endpoint},
		"10.68.0.2": {Address: "10.68.0.2", Machine: "west"},
	}
	c.Tunnel = &network
	must(t, c.ValidateCredentials())
	return c
}

func tunnelFixture(t *testing.T, ready bool) (*session, *transcript) {
	t.Helper()
	s, f := fixture(t, ready)
	c := withTunnel(t, inventory(t))
	m, h, err := target(c, instance.Installing)
	must(t, err)
	s.m, s.binding.intent = m, h
	f.talos[links] += resource(links, "wg0", `{"index":7,"type":"nohdr","kind":"wireguard","mtu":1420,
		"flags":"UP,POINTTOPOINT,RUNNING,NOARP,LOWER_UP","operationalState":"unknown","linkState":false,
		"wireguard":{"publicKey":"`+c.Tunnel.Peers["first"].PublicKey+`","listenPort":51920,"firewallMark":0,"peers":[]}}`)
	f.talos[addrs] += resource(addrs, "wg0/10.68.0.1/32", `{"address":"10.68.0.1/32","local":"10.68.0.1",
		"linkName":"wg0","linkIndex":7,"family":"inet4","scope":"global","flags":"permanent"}`)
	f.talos[specs] = resource(specs, "etcd", `{"name":"example","advertisedAddresses":["10.68.0.1"],
		"listenPeerAddresses":["10.68.0.1"],"listenClientAddresses":["127.0.0.1","10.68.0.1"],"extraArgs":{}}`)
	if ready {
		f.talos["etcd members"] = strings.ReplaceAll(f.talos["etcd members"], "https://"+ip, "https://"+nodeIP)
		f.kube[mainNode] = strings.ReplaceAll(f.kube[mainNode], ip, nodeIP)
	}
	key := c.Tunnel.Operator.PublicKey
	mutate(t, f.talos, links, `"peers":[]`, `"peers":[{"publicKey":"`+key+`","allowedIPs":["10.68.0.254/32"],"persistentKeepaliveInterval":"0s"}]`)
	f.talos[routes] = resource(routes, "inet4//10.68.0.254/32/1024",
		`{"family":"inet4","dst":"10.68.0.254/32","src":"10.68.0.1","outLinkIndex":7,"outLinkName":"wg0",
		"table":"main","priority":1024,"scope":"link","type":"unicast","protocol":"static"}`)
	// Only RPC metadata and client output move. The uplink retains ip.
	for kind, body := range f.talos {
		switch kind {
		case etcdStatus, etcdDir, "etcd members":
			f.talos[kind] = strings.ReplaceAll(body, ip, nodeIP)
		default:
			f.talos[kind] = strings.ReplaceAll(body, `"node":"`+ip+`"`, `"node":"`+nodeIP+`"`)
		}
	}
	mutate(t, f.talos, "version --json", `"features":`, `"metadata":{"hostname":"`+nodeIP+`"},"features":`)
	return s, f
}

func TestCommissionWithOperator(t *testing.T) {
	s, f := tunnelFixture(t, false)
	p, err := s.check()
	must(t, err)
	mutate(t, f.talos, links, `"allowedIPs":`, `"endpoint":"192.168.10.11:1234","allowedIPs":`)
	must(t, s.bootstrap(p, currentReservation))
	if f.dispatch.Load() != 1 || namespace(routes) != "network" {
		t.Fatal("commissioning with a roaming operator")
	}
	s, _ = tunnelFixture(t, true)
	if uid, err := s.ready(); uid != namespaceID || err != nil {
		t.Fatal("readiness with an unknown operator endpoint", err)
	}
}

func TestOperatorDriftStopsCommissioning(t *testing.T) {
	s, f := tunnelFixture(t, false)
	f.talos[routes] = strings.Replace(resource(routes, "inet4/192.0.2.1//1024", `{"family":"inet4","dst":"","gateway":"192.0.2.1","outLinkName":"enp1s0"}`), ip, nodeIP, 1)
	if p, err := s.check(); p != nil || !errors.Is(err, ErrIdentity) {
		t.Fatal("a physical default route cannot replace the operator route", err)
	}
	for _, tc := range []struct{ name, kind, before, after string }{
		{"management RPC metadata", "version --json", nodeIP, ip},
		{"management RPC source", links, nodeIP, ip},
		{"missing physical address", addrs, `"address":"` + ip + `/32"`, `"address":"` + nodeIP + `/32"`},
		{"wrong key", links, `"peers":[{"publicKey":"`, `"peers":[{"publicKey":"other`},
		{"wrong address", links, "10.68.0.254/32", "10.68.0.253/32"},
		{"missing peer", links, `"peers":[`, `"peers":[],"other":[`},
		{"wrong source", routes, "10.68.0.1", "192.0.2.10"},
		{"wrong destination", routes, `"dst":"10.68.0.254/32"`, `"dst":"10.68.0.2/32"`},
		{"wrong link", routes, "wg0", "enp1s0"},
		{"unknown origin", routes, `"namespace":"network"`, `"namespace":"other"`},
		{"wrong route origin", routes, `{"node":`, `{"unverified":`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f := tunnelFixture(t, false)
			p, err := s.check()
			must(t, err)
			mutate(t, f.talos, tc.kind, tc.before, tc.after)
			if err := s.bootstrap(p, currentReservation); err == nil || errors.Is(err, ErrPending) || f.dispatch.Load() != 0 {
				t.Fatal("unsafe operator dispatch", err)
			}
			s, f = tunnelFixture(t, true)
			mutate(t, f.talos, tc.kind, tc.before, tc.after)
			if uid, err := s.ready(); uid != "" || err == nil || errors.Is(err, ErrPending) {
				t.Fatal("operator drift at readiness", err)
			}
		})
	}
}

func TestOperatorRejectsPublicEtcdMetadata(t *testing.T) {
	for _, kind := range []string{etcdStatus, etcdDir, "etcd members"} {
		t.Run(kind, func(t *testing.T) {
			ready := kind == "etcd members"
			s, f := tunnelFixture(t, ready)
			mutate(t, f.talos, kind, nodeIP, ip)
			if _, err := s.inspect(ready); err == nil || errors.Is(err, ErrPending) {
				t.Fatal("management node label on a private client", err)
			}
		})
	}
}

func TestCommissioningThroughPrivateClients(t *testing.T) {
	c, pair := syntheticClientsAt(t, nodeIP)
	c = withTunnel(t, c)
	// A waiting worker sorts before the hub but has no address on wg0.
	c.Machines["ahead"] = coreapi.Machine{Role: "worker", Address: "192.0.2.11"}
	c.Machines["west"] = coreapi.Machine{Role: "worker", Address: "192.0.2.12"}
	s, first := tunnelFixture(t, false)
	mutate(t, first.talos, addrs, `"local":"10.68.0.1",`, "")
	ctx := t.Context()
	native, err := open(ctx, c, pair, instance.Installing)
	must(t, err)
	defer native.close()
	if native.m.nodeIP != nodeIP {
		t.Fatal("wrong endpoint")
	}
	s.binding = native.binding
	p, err := s.check()
	must(t, err)
	c.Cluster.Trust.Pending = instance.StartingEtcd
	must(t, s.recheck(p))
	waiting := c.Machines["ahead"]
	c.Machines["ahead"] = coreapi.Machine{Role: "worker", Address: "192.0.2.13"}
	if err := Bootstrap(ctx, c, pair, p, currentReservation); !errors.Is(err, ErrProof) {
		t.Fatal("proof allowed a different waiting inventory", err)
	}
	c.Machines["ahead"] = waiting
	changed, other := c, *c.Tunnel
	other.Endpoint = "203.0.113.9:51920"
	other.Members = maps.Clone(other.Members)
	other.Members[nodeIP] = networkingapi.NetworkMember{Address: nodeIP, Machine: "first", Endpoint: other.Endpoint}
	changed.Tunnel = &other
	if err := Bootstrap(ctx, changed, pair, p, currentReservation); !errors.Is(err, ErrProof) {
		t.Fatal("proof allowed a different public endpoint", err)
	}
	must(t, s.bootstrap(p, currentReservation))
	if err := Bootstrap(ctx, c, pair, p, currentReservation); !errors.Is(err, ErrProof) {
		t.Fatal("proof allowed a second dispatch")
	}
	ready, second := tunnelFixture(t, true)
	mutate(t, second.talos, links, `"operationalState":"unknown","linkState":false`, `"operationalState":"up","linkState":true`)
	uid, err := ready.ready()
	must(t, err)
	if uid != namespaceID || first.dispatch.Load() != 1 {
		t.Fatal("wrong readiness or dispatch count")
	}
}

func TestCommissioningRejectsWorkerJoinAndBoundCluster(t *testing.T) {
	c := withTunnel(t, inventory(t))
	c.Machines["ahead"] = coreapi.Machine{Role: "worker", Address: "192.0.2.12"}
	w := c.Machines["first"]
	w.Role, w.Hostname, w.Address = "worker", "worker-host", "192.0.2.11"
	w.Provisioning, w.ObservedLink = nil, "enp1s0"
	w.Identity.UUID, w.Identity.MAC = "59e927e5-2450-46c9-8682-07af5d6e0fd9", "02:00:00:00:00:11"
	c.Machines["west"] = w
	key, err := networking.PublicKey(bytes.Repeat([]byte{0x61}, 32))
	must(t, err)
	c.Tunnel.Peers["west"] = networkplan.WireGuardPeer{Address: "10.68.0.2", PublicKey: key}
	c.Cluster.Trust.SystemUID, c.Cluster.Trust.Joining = namespaceID, "west"
	must(t, c.ValidateCredentials())

	s, _ := tunnelFixture(t, false)
	p, err := s.check()
	must(t, err)
	ctx := t.Context()
	// Invalid targets must be rejected before attempting to open clients.
	for _, tc := range []struct{ joining, phase string }{
		{"west", instance.Installing}, {"west", instance.StartingEtcd},
		{"first", instance.Installing}, {"first", instance.StartingEtcd},
		{"", instance.Installing}, {"", instance.StartingEtcd}, {"", ""},
	} {
		c.Cluster.Trust.Joining, c.Cluster.Trust.Pending = tc.joining, tc.phase
		if got, err := Check(ctx, c, nil); got != nil || !errors.Is(err, ErrRequest) {
			t.Fatal("created a proof for a bound cluster", tc, err)
		}
		if uid, err := Ready(ctx, c, nil); uid != "" || !errors.Is(err, ErrRequest) {
			t.Fatal("accepted a bound cluster as the initial control plane", tc, err)
		}
		if !errors.Is(Bootstrap(ctx, c, nil, p, currentReservation), ErrRequest) || !p.valid() {
			t.Fatal("a bound cluster reached the dispatch path", tc)
		}
	}
}

func TestTunnelDriftBlocksDispatchAndReadiness(t *testing.T) {
	expected := withTunnel(t, inventory(t)).Tunnel.Peers["first"].PublicKey
	different, err := networking.PublicKey(bytes.Repeat([]byte{0x61}, 32))
	must(t, err)
	for _, tc := range []struct{ name, kind, before, after string }{

		{"management moved", addrs, `"linkName":"enp1s0"`, `"linkName":"wg0"`},
		{"different valid public key", links, expected, different},
		{"missing public key", links, `"publicKey"`, `"other"`},
		{"wrong listener", links, "51920", "51820"},
		{"wrong MTU", links, "1420", "1419"},
		{"wrong kind", links, `"kind":"wireguard"`, `"kind":"dummy"`},
		{"wrong type", links, "nohdr", "ether"},
		{"missing ethtool field", links, `"linkState":false,`, ""},
		{"operationally down", links, "unknown", "down"},
		{"not up", links, "UP,POINTTOPOINT", "POINTTOPOINT"},
		{"no carrier", links, ",LOWER_UP", ""},
		{"not running", links, ",RUNNING", ""},
		{"unknown peers", links, `"peers":[`, `"peers":null,"other":[`},
		{"missing peer evidence", links, `"peers":[`, `"other":[`},
		{"unexpected peer", links, `"peers":[`, `"peers":[{"publicKey":"SECRET"},`},
		{"unexpected secret", links, `"peers":[`, `"privateKey":"SECRET","peers":[`},
		{"packet mark", links, `"firewallMark":0`, `"firewallMark":1`},
		{"missing packet mark", links, `"firewallMark":0,`, ""},
		{"wrong link index", addrs, `"linkIndex":7`, `"linkIndex":8`},
		{"wrong address ID", addrs, "wg0/10.68.0.1/32", "wg0/10.68.0.2/32"},
		{"wrong address", addrs, `"address":"10.68.0.1/32"`, `"address":"10.68.0.2/32"`},
		{"wrong prefix", addrs, `"address":"10.68.0.1/32"`, `"address":"10.68.0.1/24"`},
		{"wrong local", addrs, `"local":"10.68.0.1"`, `"local":"192.0.2.10"`},
		{"wrong family", addrs, "inet4", "inet6"},
		{"wrong scope", addrs, "global", "link"},
		{"tentative", addrs, "permanent", "tentative"},
		{"advertise management", specs, `"advertisedAddresses":["10.68.0.1"]`, `"advertisedAddresses":["192.0.2.10"]`},
		{"peer wildcard", specs, `"listenPeerAddresses":["10.68.0.1"]`, `"listenPeerAddresses":["0.0.0.0"]`},
		{"extra listener", specs, `"listenPeerAddresses":["10.68.0.1"]`, `"listenPeerAddresses":["10.68.0.1","192.0.2.10"]`},
		{"client wildcard", specs, `"127.0.0.1","10.68.0.1"`, `"0.0.0.0"`},
		{"missing loopback", specs, `"127.0.0.1",`, ""},
		{"missing client", specs, `"listenClientAddresses"`, `"other"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f := tunnelFixture(t, false)
			p, err := s.check()
			must(t, err)
			mutate(t, f.talos, tc.kind, tc.before, tc.after)
			if err := s.bootstrap(p, currentReservation); err == nil || errors.Is(err, ErrPending) || errors.Is(err, ErrAmbiguous) || strings.Contains(err.Error(), "SECRET") || f.dispatch.Load() != 0 {
				t.Fatal("contradictory evidence at dispatch", err)
			}
			s, f = tunnelFixture(t, true)
			mutate(t, f.talos, tc.kind, tc.before, tc.after)
			if uid, err := s.ready(); uid != "" || err == nil || errors.Is(err, ErrPending) || strings.Contains(err.Error(), "SECRET") {
				t.Fatal("contradictory evidence at readiness", err)
			}
		})
	}
}

func TestTunnelEnrollmentCannotFallBackToManagement(t *testing.T) {
	c := withTunnel(t, inventory(t))
	c.Tunnel.Peers = nil
	if _, _, err := target(c, instance.Installing); !errors.Is(err, ErrRequest) {
		t.Fatal("missing peer assignment", err)
	}
	c = withTunnel(t, inventory(t))
	c.Machines["first"].Provisioning.Link = "wg0"
	if _, _, err := target(c, instance.Installing); !errors.Is(err, ErrRequest) {
		t.Fatal("same physical and tunnel interface name", err)
	}
}

func TestTunnelRequiresPositiveAndUniqueEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, kind, extra string
		want              error
	}{
		{"missing interface", links, "", ErrPending},
		{"missing address", addrs, "", ErrPending},
		{"alias interface", links, resource(links, "other", `{"index":7}`), ErrIdentity},
		{"duplicate key", links, resource(links, "other", `{"index":11,"wireguard":{"publicKey":"KEY"}}`), ErrIdentity},
		{"extra address", addrs, resource(addrs, "wg0/10.68.0.2/32", `{"linkName":"wg0","linkIndex":7,"address":"10.68.0.2/32"}`), ErrIdentity},
		{"duplicate IP", addrs, resource(addrs, "other/10.68.0.1/32", `{"linkName":"other","linkIndex":11,"address":"10.68.0.1/32"}`), ErrIdentity},
		{"mapped alias", addrs, resource(addrs, "other/::ffff:10.68.0.1/128", `{"linkName":"other","linkIndex":11,"address":"::ffff:10.68.0.1/128"}`), ErrIdentity},
		{"wrong local alias", addrs, resource(addrs, "other/10.68.0.5/32", `{"linkName":"other","linkIndex":11,"address":"10.68.0.5/32","local":"10.68.0.1"}`), ErrIdentity},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f := tunnelFixture(t, false)
			if tc.extra == "" {
				_, direct := fixture(t, false)
				f.talos[tc.kind] = strings.ReplaceAll(direct.talos[tc.kind], `"node":"`+ip+`"`, `"node":"`+nodeIP+`"`)
			} else {
				f.talos[tc.kind] += strings.NewReplacer("KEY", s.m.tunnel.Peers["first"].PublicKey, `"node":"`+ip+`"`, `"node":"`+nodeIP+`"`).Replace(tc.extra)
			}
			if p, err := s.check(); p != nil || !errors.Is(err, tc.want) || f.dispatch.Load() != 0 {
				t.Fatal("invalid tunnel evidence", err)
			}
		})
	}
}

func TestTunnelReadinessSeparatesManagementAndNodeAddresses(t *testing.T) {
	for _, tc := range []struct{ name, kind, before, after string }{
		{"management metadata", "etcd members", nodeIP, ip},
		{"public peer URL", "etcd members", nodeIP + ":2380", ip + ":2380"},
		{"public client URL", "etcd members", nodeIP + ":2379", ip + ":2379"},
		{"transport endpoint", "etcd members", nodeIP + ":2379", "203.0.113.8:2379"},
		{"public InternalIP", mainNode, nodeIP, ip},
		{"missing InternalIP", mainNode, "InternalIP", "ExternalIP"},
		{"duplicate InternalIP", mainNode, `"addresses":[`, `"addresses":[{"type":"InternalIP","address":"10.68.0.1"},`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f := tunnelFixture(t, true)
			api := f.talos
			if tc.kind == mainNode {
				api = f.kube
			}
			mutate(t, api, tc.kind, tc.before, tc.after)
			if uid, err := s.ready(); uid != "" || err == nil || f.dispatch.Load() != 0 {
				t.Fatal("misdirected cluster became ready", err)
			}
		})
	}
	s, f := tunnelFixture(t, true)
	read := s.kube
	s.kube = func(path string) ([]byte, error) {
		if path == mainNode {
			mutate(t, f.talos, links, "51920", "51820")
		}
		return read(path)
	}
	if uid, err := s.ready(); uid != "" || !errors.Is(err, ErrIdentity) {
		t.Fatal("tunnel changed during Kubernetes readback", err)
	}
}
