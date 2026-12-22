package observe

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/networking/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/infrastructure/networking"
)

func routeRecord(ip, id, fields string) string {
	return fmt.Sprintf(`{"node":%q,"metadata":{"type":"RouteStatuses.net.talos.dev","namespace":"network","phase":"running","id":%q},"spec":{%s}}`+"\n", ip, id, fields)
}

func peerRoute(ip, src, peer string) string {
	return routeRecord(ip, "inet4//"+peer+"/32/1024",
		fmt.Sprintf(`"family":"inet4","dst":"%s/32","src":%q,"gateway":"","outLinkIndex":7,"outLinkName":"wg0","table":"main","priority":1024,"scope":"link","type":"unicast","protocol":"static","flags":""`, peer, src))
}

func routeTranscript(c instance.Config, name, ip string) string {
	own := c.NodeAddress(name)
	var out strings.Builder
	if name == c.Tunnel.Hub && c.Tunnel.Operator != nil {
		out.WriteString(peerRoute(ip, own, c.Tunnel.Operator.Address))
	}
	for _, peer := range c.Names() {
		if peer != name {
			out.WriteString(peerRoute(ip, own, c.NodeAddress(peer)))
		}
	}
	out.WriteString(routeRecord(ip, "local/inet4//"+own+"/32/0",
		fmt.Sprintf(`"family":"inet4","dst":"%s/32","src":%q,"gateway":"","outLinkIndex":7,"outLinkName":"wg0","table":"local","priority":0,"scope":"host","type":"local","protocol":"kernel","flags":""`, own, own)))
	out.WriteString(routeRecord(ip, "inet4/192.0.2.1//1024", `"family":"inet4","dst":"","gateway":"192.0.2.1","outLinkIndex":2,"outLinkName":"ens3","table":"main","priority":1024,"scope":"global","type":"unicast","protocol":"dhcp"`))
	out.WriteString(routeRecord(ip, "inet4/10.244.1.0/10.244.1.0/24/0", `"family":"inet4","dst":"10.244.1.0/24","gateway":"10.244.1.0","outLinkName":"flannel.1","outLinkIndex":8,"table":"main","type":"unicast","scope":"global"`))
	out.WriteString(routeRecord(ip, "ens3/inet6//fe80::/64/256", `"family":"inet6","dst":"fe80::/64","outLinkName":"ens3","outLinkIndex":2,"table":"main","priority":256,"type":"unicast","scope":"global"`))
	return out.String()
}

func TestOperatorPersistsThroughWorkerExtension(t *testing.T) {
	c := memberIntent(t, instance.Installing)
	c.Tunnel.Operator = testOperator(t)
	prior, desired := memberViews(t, c)
	f := memberTranscript(t, prior)
	if _, err := buildCheck(t, prior, nil).observe(t.Context(), f); err != nil {
		t.Fatal("bound preflight", err)
	}
	check := buildCheck(t, c, map[string]bool{"beacon": true})
	data := f.talosData[hubNodeIP]
	op := c.Tunnel.Operator
	// Either status may lag the new worker, but neither can lose the operator.
	for _, slow := range []string{observedLinks, observedRoutes} {
		f.setPeers(prior, "beacon")
		old := data[slow]
		f.setPeers(desired, "beacon")
		data[slow] = old
		if _, err := check.observe(t.Context(), f); !errors.Is(err, ErrJoinPending) {
			t.Fatal("expected a safe transition", slow, err)
		}
		replaceMember(t, data, observedLinks, op.PublicKey, "UNPRINTABLE")
		requireMemberFailure(t, check, f)
		f.setPeers(desired, "beacon")
		data[slow] = old
		replaceMember(t, data, observedRoutes, peerRoute(hubNodeIP, hubNodeIP, op.Address), "")
		requireMemberFailure(t, check, f)
		f.setPeers(desired, "beacon")
		if _, err := check.observe(t.Context(), f); err != nil {
			t.Fatal("new worker with the enrolled operator", err)
		}
	}
	invalid := *prior.Tunnel
	invalid.Operator = nil
	if node, issue := probeNetwork(t.Context(), f, desired, "beacon", &invalid); issue == "" || node.machine.Phase != reconcile.Mismatch {
		t.Fatal("a worker extension cannot change the operator")
	}
}

func TestJoinedWorkerCannotInheritOperator(t *testing.T) {
	c := memberIntent(t, instance.Installing)
	op := testOperator(t)
	c.Tunnel.Operator = op
	_, desired := memberViews(t, c)
	f := memberTranscript(t, desired)
	check := buildCheck(t, c, nil)
	if boot, err := check.observe(t.Context(), f); boot != westBoot || err != nil {
		t.Fatal("operator should be present on the hub alone", err)
	}
	for _, tc := range []struct{ name, kind, before, after string }{
		{"operator route", observedRoutes, "", peerRoute(westIP, westIP, op.Address)},
		{"operator source", observedRoutes, `"dst":""`, `"dst":"","src":"` + op.Address + `"`},
		{"operator key", observedLinks, c.Tunnel.Peers["beacon"].PublicKey, op.PublicKey},
		{"operator allowed IP", observedLinks, `"AllowedIPs":[`, `"AllowedIPs":["` + op.Address + `/32",`},
		{"operator local alias", observedAddresses, `"linkName":"ens3"`, `"linkName":"ens3","local":"` + op.Address + `"`},
		{"operator on another interface", observedLinks, `"index":2`, `"index":2,"wireguard":{"peers":[{"publicKey":"` + op.PublicKey + `"}]}`},
		{"operator subnet on another interface", observedLinks, `"index":2`, `"index":2,"wireguard":{"peers":[{"allowedIPs":["10.68.0.0/24"]}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := memberTranscript(t, desired)
			replaceMember(t, f.talosData[westIP], tc.kind, tc.before, tc.after)
			requireMemberFailure(t, check, f)
			requireMemberFailure(t, buildCheck(t, desired, nil), f)
		})
	}
}

func TestRouteAndPeerUpdatesConvergeIndependently(t *testing.T) {
	c := memberIntent(t, instance.Prepared)
	prior, desired := memberViews(t, c)
	for name, ip := range map[string]string{"beacon": hubNodeIP, "east": eastIP} {
		for _, slow := range []string{observedLinks, observedRoutes} {
			f := memberTranscript(t, prior)
			old := f.talosData[ip][slow]
			f.setPeers(desired, name)
			current := f.talosData[ip][slow]
			f.talosData[ip][slow] = old
			check := buildCheck(t, c, map[string]bool{name: true})
			if boot, err := check.observe(t.Context(), f); boot != "" || !errors.Is(err, ErrJoinPending) {
				t.Fatal(name, slow, "expected a pending read", err)
			}
			// A stale status cannot hide a separate identity mismatch.
			id := f.kubeData[systemPath]
			replaceMember(t, f.kubeData, systemPath, c.Cluster.Trust.SystemUID, westBoot)
			requireMemberFailure(t, check, f)
			f.kubeData[systemPath] = id
			requireMemberFailure(t, buildCheck(t, c, nil), f)
			f.talosData[ip][slow] = current
			if _, err := check.observe(t.Context(), f); err != nil {
				t.Fatal(name, slow, err)
			}
		}
	}
}

func TestTrialRejectsConflictingRoutesEvenWhilePeersLag(t *testing.T) {
	c := memberIntent(t, instance.Installing)
	prior, desired := memberViews(t, c)
	check := buildCheck(t, c, map[string]bool{"beacon": true})
	routes := routeTranscript(desired, "beacon", hubNodeIP)
	own := c.NodeAddress("beacon")
	for _, tc := range []struct{ name, before, after string }{
		{"missing existing peer", peerRoute(hubNodeIP, own, eastIP), ""},
		{"duplicate route", "", peerRoute(hubNodeIP, own, eastIP)},
		{"unassigned address", "", peerRoute(hubNodeIP, own, "10.68.0.9")},
		{"other uplink", `"outLinkName":"wg0"`, `"outLinkName":"ens3"`},
		{"wrong index", `"outLinkIndex":7`, `"outLinkIndex":2`},
		{"absent source", `"src":"10.68.0.1",`, ""},
		{"wrong source", `"src":"10.68.0.1"`, `"src":"192.0.2.10"`},
		{"gateway", `"gateway":""`, `"gateway":"192.0.2.1"`},
		{"multipath", `"gateway":""`, `"nextHops":[{"outLinkName":"wg0"}]`},
		{"blackhole", `"type":"unicast"`, `"type":"blackhole"`},
		{"broader", `"dst":"10.68.0.2/32"`, `"dst":"10.68.0.0/24"`},
		{"wrong table", `"table":"main"`, `"table":"default"`},
		{"wrong protocol", `"protocol":"static"`, `"protocol":"dhcp"`},
		{"wrong metric", `"priority":1024`, `"priority":1`},
		{"wrong scope", `"scope":"link"`, `"scope":"global"`},
		{"wrong ID", `"id":"inet4//`, `"id":"UNPRINTABLE`},
		{"missing phase", `"phase":"running",`, ""},
		{"missing destination", `"dst":"10.68.0.2/32",`, ""},
		{"wrong family", `"family":"inet4"`, `"family":"inet6"`},
		{"unexpected flags", `"flags":""`, `"flags":"trap"`},
		{"wrong local type", `"type":"local"`, `"type":"unicast"`},
		{"wrong namespace", `"namespace":"network"`, `"namespace":"network-config"`},
		{"wrong kind", "RouteStatuses", "RouteSpecs"},
		{"deleted", `"phase":"running"`, `"phase":"tearingDown"`},
		{"wrong target", hubNodeIP, eastIP},
		{"duplicate field", `"src":`, `"Src":"UNPRINTABLE","src":`},
		{"competing physical route", "", routeRecord(hubNodeIP, "inet4//10.68.0.2/32/5", `"family":"inet4","dst":"10.68.0.2/32","outLinkName":"ens3","outLinkIndex":2,"priority":5`)},
		{"competing aggregate", "", routeRecord(hubNodeIP, "inet4//10.68.0.0/24/5", `"family":"inet4","dst":"10.68.0.0/24","outLinkName":"ens3","outLinkIndex":2,"priority":5`)},
		{"tunnel default", "", routeRecord(hubNodeIP, "inet4///9", `"family":"inet4","dst":"0.0.0.0/0","outLinkName":"wg0","outLinkIndex":7`)},
		{"hidden nexthop", "", routeRecord(hubNodeIP, "inet4///9", `"family":"inet4","dst":"","nextHops":[{"outLinkName":"wg0"}]`)},
		{"IPv6 default", "", routeRecord(hubNodeIP, "wg0/inet6///9", `"family":"inet6","dst":"::/0","outLinkName":"wg0","outLinkIndex":7`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := memberTranscript(t, prior)
			f.talosData[hubNodeIP][observedRoutes] = routes
			replaceMember(t, f.talosData[hubNodeIP], observedRoutes, tc.before, tc.after)
			requireMemberFailure(t, check, f)
		})
	}
}

func TestInstalledSpokeNeedsSiblingRoute(t *testing.T) {
	c := memberIntent(t, instance.Installing)
	_, desired := memberViews(t, c)
	f := memberTranscript(t, desired)
	replaceMember(t, f.talosData[westIP], observedRoutes, peerRoute(westIP, westIP, eastIP), "")
	requireMemberFailure(t, buildCheck(t, c, nil), f)
	requireMemberFailure(t, buildCheck(t, desired, nil), f)
	node, issue := probeTalos(t.Context(), f, desired, "west")
	if node.machine.Phase != reconcile.Mismatch || issue == "" || node.machine.Tunnel != nil {
		t.Fatal("ordinary observation accepted missing sibling route")
	}
}

func TestHubPermitsLocalKernelRoutesAlongsideRecovery(t *testing.T) {
	c, f := tunnelReady(t)
	multicast := routeRecord(hubNodeIP, "local/wg0/inet6//ff00::/8/256", `"family":"inet6","dst":"ff00::/8","outLinkName":"wg0","outLinkIndex":7,"protocol":"kernel","table":"local","scope":"global","type":"multicast","priority":256`)
	for _, local := range []bool{false, true} {
		routes := routeTranscript(c, "beacon", hubNodeIP)
		recovery, routes, _ := strings.Cut(routes, "\n")
		if local {
			routes = strings.Replace(routes, `"src":"10.68.0.1",`, "", 1) + multicast
		} else {
			_, routes, _ = strings.Cut(routes, "\n")
		}
		f.ts[observedRoutes] = recovery + "\n" + routes
		if _, issue := probeTalos(t.Context(), f, c, "beacon"); issue != "" {
			t.Fatal("valid recovery routes", issue)
		}
	}
	routes := f.ts[observedRoutes]
	for _, raw := range []string{"", " ", "{}", routes + peerRoute(hubNodeIP, c.NodeAddress("beacon"), eastIP),
		strings.Replace(routes, `"type":"multicast"`, `"type":"unicast"`, 1),
		strings.Replace(routes, `"type":"local"`, `"type":"local","src":"10.68.0.2"`, 1),
	} {
		f.ts[observedRoutes] = raw
		if d := discover(t.Context(), f, c); reconcile.Compare(c, d.State).Converged() {
			t.Fatal("unverified routes accepted")
		}
	}
}

func TestObserveIndependentChangesAcrossPartialAdmission(t *testing.T) {
	c := memberIntent(t, instance.Prepared)
	c.Tunnel.Operator = testOperator(t)
	prior, extended := memberViews(t, c)
	transcript := memberTranscript(t, prior)
	// The hub persisted the new worker, but the registered spoke has not.
	transcript.setPeers(extended, "beacon")
	laptop, err := networking.PublicKey(bytes.Repeat([]byte{91}, 32))
	mustMember(t, err)
	prior.Tunnel.External = map[string]string{"10.68.0.42": laptop}
	prior.Tunnel.Members["10.68.0.42"] = networkingapi.NetworkMember{Address: "10.68.0.42"}
	check := buildCheck(t, prior, nil)
	check.networks = map[string]HostNetwork{}
	check.declared = extended.Tunnel
	_, err = check.observe(t.Context(), transcript)
	mustMember(t, err)
	if len(check.networks) != 2 || check.networks["beacon"].Prepared != "west" || check.networks["east"].Prepared != "" ||
		check.networks["beacon"].Evidence.Previous == nil || check.networks["east"].Evidence.Previous == nil ||
		check.networks["beacon"].Boot == "" || prior.NodeAddress("west") != "" {
		t.Fatal("did not preserve per-host worker preparation while detecting independent peer drift")
	}
	// The route alone cannot authorize a different worker identity.
	replaceMember(t, transcript.talosData[hubNodeIP], observedLinks, extended.Tunnel.Peers["west"].PublicKey, laptop)
	if _, err = check.observe(t.Context(), transcript); err == nil {
		t.Fatal("accepted a substituted worker key")
	}
}
