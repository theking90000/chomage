package talosconfig

import (
	"bytes"
	"context"
	"crypto/sha256"
	"net/netip"
	"reflect"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/api"
	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/networking"
)

func peerFixture(t *testing.T) (*joinFixture, []byte) {
	t.Helper()
	f := queued(t)
	s := synthetic(t)
	trust, tc, kc, err := InitialClients(t.Context(), s)
	must(t, err)
	clear(tc)
	clear(kc)
	trust.Pending = instance.Prepared
	f.c.Cluster.Trust = trust
	return f, s.Secrets
}

func initialPayload(t *testing.T, f *joinFixture, secrets []byte) []byte {
	t.Helper()
	var r Request
	var err error
	if name := f.c.Cluster.Trust.Joining; name == "" {
		r, err = InstallationRequest(f.c, f.keys["beacon"])
	} else {
		r, err = WorkerRequest(f.c, f.keys[name])
	}
	must(t, err)
	defer clear(r.NetworkPatch)
	r.Secrets = secrets
	raw, err := Generate(t.Context(), r)
	must(t, err)
	t.Cleanup(func() { clear(raw) })
	return raw
}

func checkedPeerPlan(t *testing.T, f *joinFixture, name string, secrets, original []byte) PeerChange {
	t.Helper()
	before, err := ConfigDigest(original)
	must(t, err)
	keyHash, exportHash := sha256.Sum256(f.keys[name]), sha256.Sum256(secrets)
	change, err := PlanPeerChange(t.Context(), f.c, name, original, f.keys[name], secrets, nil)
	must(t, err)
	t.Cleanup(func() { clear(change.Payload) })
	if keyHash != sha256.Sum256(f.keys[name]) || exportHash != sha256.Sum256(secrets) {
		t.Fatal("planner modified caller-owned inputs")
	}
	after, err := ConfigDigest(change.Payload)
	must(t, err)
	if before == after || before != change.Previous || after != change.Desired {
		t.Fatal("peer plan did not continue the original native configuration")
	}
	return change
}

func TestAdmissionKeepsInstalledSANsWithoutProvisioning(t *testing.T) {
	f, secrets := peerFixture(t)
	r, err := InstallationRequest(f.c, f.keys["beacon"])
	must(t, err)
	defer clear(r.NetworkPatch)
	m := f.c.Machines["beacon"]
	r.AdditionalSANs = []netip.Addr{ip(m.Address)}
	r.Secrets = secrets
	raw, err := Generate(t.Context(), r)
	must(t, err)
	defer clear(raw)
	m.ObservedLink, m.Provisioning = m.Uplink(), nil
	f.c.Machines["beacon"] = m
	f.enroll(t, "west")
	change := checkedPeerPlan(t, f, "beacon", secrets, raw)
	docs, err := configDocuments(change.Payload)
	must(t, err)
	if !stringsMatch(list(docs[""], "machine", "certSANs"), r.sans()) ||
		!stringsMatch(list(docs["KubeAPIServerConfig"], "certExtraSANs"), r.sans()) {
		t.Fatal("a peer change modified the installed certificate identities")
	}
}

func TestNativePeerChanges(t *testing.T) {
	f, secrets := peerFixture(t)
	hub := initialPayload(t, f, secrets)
	f.enroll(t, "west")
	first := checkedPeerPlan(t, f, "beacon", secrets, hub)
	repeat := checkedPeerPlan(t, f, "beacon", secrets, hub)
	if first.Desired != repeat.Desired || !bytes.Equal(first.Payload, repeat.Payload) {
		t.Fatal("native configuration is not reproducible")
	}
	west := initialPayload(t, f, secrets)
	f.enroll(t, "east")
	second := checkedPeerPlan(t, f, "beacon", secrets, first.Payload)
	prior := checkedPeerPlan(t, f, "west", secrets, west)
	hubDocs, err := configDocuments(second.Payload)
	must(t, err)
	spokeDocs, err := configDocuments(prior.Payload)
	must(t, err)
	ex, err := parseSecrets(secrets)
	must(t, err)
	transport := "NetworkRuleConfig/chomage-wireguard"
	if len(list(hubDocs[transport], "ingress")) != 1 || len(members(hubDocs["WireguardConfig/wg0"], "peers")) != 3 ||
		!ex.excludesSigners(prior.Payload) || !bytes.Contains(second.Payload, []byte(ex.Certs.OS.Key)) {
		t.Fatal("wrong hub transport sources, peer count or role key custody")
	}
	peers := members(spokeDocs["WireguardConfig/wg0"], "peers")
	if len(peers) != 1 || peers[0]["publicKey"] != f.c.Tunnel.Peers["beacon"].PublicKey ||
		!stringsMatch(list(peers[0], "allowedIPs"), []string{f.c.NodeAddress("beacon") + "/32", f.c.NodeAddress("east") + "/32"}) {
		t.Fatal("the previous worker must route exactly the hub and new peer through the hub")
	}
}

func TestAdmissionKeepsExistingNamedLink(t *testing.T) {
	f, secrets := peerFixture(t)
	r, mesh, err := installationTarget(f.c, "controlplane")
	must(t, err)
	node := mesh.Nodes["beacon"]
	node.MAC = ""
	mesh.Nodes["beacon"] = node
	r, err = r.withNetwork(mesh, "beacon", f.keys["beacon"])
	must(t, err)
	defer clear(r.NetworkPatch)
	r.Secrets = secrets
	raw, err := Generate(t.Context(), r)
	must(t, err)
	defer clear(raw)
	f.enroll(t, "west")
	change := checkedPeerPlan(t, f, "beacon", secrets, raw)
	docs, err := configDocuments(change.Payload)
	must(t, err)
	if docs["LinkAliasConfig/uplink0"] != nil || docs["DHCPv4Config/ens3"] == nil {
		t.Fatal("peer admission changed an existing name-bound interface")
	}
}

func TestStaticUplinkSurvivesAdmission(t *testing.T) {
	f, secrets := controlPlaneFixture(t, "")
	f.c.Cluster.Trust.ServiceAccountIssuer = "https://10.68.0.1:6443"
	f.enroll(t, "west")
	m := f.c.Machines["west"]
	m.Role, m.Address = "controlplane", "192.0.2.20"
	static := &coreapi.StaticIPv4{
		Prefix: cidr("192.0.2.20/24"), Gateway: ip("198.51.100.1"),
		Resolvers: []netip.Addr{ip("192.0.2.53"), ip("203.0.113.53")},
	}
	m.ObservedIPv4 = static
	f.c.Machines["west"] = m
	f.c.Cluster.Trust.Pending = instance.Installing
	r, err := InstallationRequest(f.c, f.keys["west"])
	must(t, err)
	defer clear(r.NetworkPatch)
	r.Secrets = secrets
	raw, err := Generate(t.Context(), r)
	must(t, err)
	defer clear(raw)
	must(t, VerifySingle(f.c, r.Installer, raw))
	docs, err := configDocuments(raw)
	must(t, err)
	if !reflect.DeepEqual(docs["LinkAliasConfig/uplink0"], uplinkAlias(m.Identity.MAC)) {
		t.Fatal("wrong installed NIC selector")
	}
	routes := members(docs["LinkConfig/uplink0"], "routes")
	if len(routes) != 2 || text(routes[0], "destination") != "198.51.100.1/32" ||
		text(routes[1], "gateway") != "198.51.100.1" || docs["DHCPv4Config/uplink0"] != nil {
		t.Fatal("missing direct route to off-prefix gateway")
	}
	// A fresh checkout has no Debian observations.
	m.ObservedIPv4 = nil
	f.c.Machines["west"] = m
	if VerifySingle(f.c, r.Installer, raw) == nil {
		t.Fatal("accepted a static payload for a DHCP target")
	}
	f.enroll(t, "east")
	east := f.c.Machines["east"]
	east.Role = "controlplane"
	f.c.Machines["east"] = east
	change := checkedPeerPlan(t, f, "west", secrets, raw)
	changed, err := configDocuments(change.Payload)
	must(t, err)
	got, err := installedIPv4(changed, networking.UplinkAlias)
	if err != nil || !reflect.DeepEqual(got, static) {
		t.Fatal("admission changed the static uplink", err)
	}
	next, err := PlanPeerChange(t.Context(), f.c, "west", change.Payload, f.keys["west"], secrets, nil)
	must(t, err)
	if next.Payload != nil || next.Previous != next.Desired {
		t.Fatal("repeated a completed peer change")
	}
}

func TestPeerPlanRefusals(t *testing.T) {
	f, secrets := peerFixture(t)
	original := initialPayload(t, f, secrets)
	valid := f.c
	key := f.keys["beacon"]
	refuse := func(ctx context.Context, c instance.Config, name string, private, export []byte) {
		t.Helper()
		result, err := PlanPeerChange(ctx, c, name, original, private, export, nil)
		if err == nil || strings.Contains(err.Error(), marker) || result.Payload != nil ||
			result.Previous != [32]byte{} || result.Desired != [32]byte{} {
			t.Fatal("unsafe or partial peer plan returned")
		}
	}
	refuse(t.Context(), valid, "beacon", key, secrets)
	f.enroll(t, "west")
	valid = f.c
	for _, name := range []string{"", "west", "ahead", "missing"} {
		refuse(t.Context(), valid, name, f.keys[name], secrets)
	}
	for _, stage := range []string{"", instance.Installing, instance.StartingEtcd} {
		c := valid
		c.Cluster.Trust.Pending = stage
		refuse(t.Context(), c, "beacon", key, secrets)
	}
	for _, change := range []func(*instance.Config){
		func(c *instance.Config) { c.Tunnel = nil },
		func(c *instance.Config) { c.Cluster.Trust.SystemUID = "" },
		func(c *instance.Config) { c.Cluster.Trust.TalosCA = "sha256:" + strings.Repeat("a", 64) },
		func(c *instance.Config) { c.Cluster.Trust.KubernetesCA = "sha256:" + strings.Repeat("b", 64) },
		func(c *instance.Config) { c.Cluster.Talos = "v1.14.9" },
	} {
		c := valid
		change(&c)
		refuse(t.Context(), c, "beacon", key, secrets)
	}
	refuse(t.Context(), valid, "beacon", f.keys["west"], secrets)
	refuse(t.Context(), valid, "beacon", key, []byte(marker))
	refuse(t.Context(), valid, "beacon", key, synthetic(t).Secrets)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	refuse(ctx, valid, "beacon", key, secrets)
}

func TestPeerDeltaRejectsOtherEdits(t *testing.T) {
	f, secrets := peerFixture(t)
	hub := initialPayload(t, f, secrets)
	f.enroll(t, "west")
	first := checkedPeerPlan(t, f, "beacon", secrets, hub)
	type edit struct {
		id     string
		change func(object)
	}
	check := func(target string, previous, desired []byte, cases map[string]edit) {
		t.Helper()
		view, next, err := f.c.JoinNetworks()
		must(t, err)
		// Isolate semantic edits from harmless reserialization.
		_, err = verifyPeerChange(previous, altered(t, desired, "", func(object) {}), view, next, target, f.c.Cluster.Trust.Joining, nil)
		must(t, err)
		reject := func(t *testing.T, data []byte) {
			t.Helper()
			got, err := verifyPeerChange(previous, data, view, next, target, f.c.Cluster.Trust.Joining, nil)
			if err == nil || got.Payload != nil || strings.Contains(err.Error(), marker) {
				t.Fatal("unapproved delta was accepted or error exposed input")
			}
		}

		reject(t, previous)
		reject(t, nil)
		for name, tc := range cases {
			t.Run(name, func(t *testing.T) { reject(t, altered(t, desired, tc.id, tc.change)) })
		}
	}
	const wg = "WireguardConfig/wg0"
	const rule = "NetworkRuleConfig/chomage-"
	check("beacon", hub, first.Payload, map[string]edit{
		"signing key":       {"", func(d object) { at(d, "machine", "ca").(object)["key"] = marker }},
		"join credential":   {"", func(d object) { d["cluster"].(object)["token"] = marker }},
		"etcd":              {"", func(d object) { delete(d["cluster"].(object), "etcd") }},
		"disk":              {"UnattendedInstallConfig", func(d object) { d["provisioning"].(object)["wipe"] = true }},
		"identity":          {"HostnameConfig", func(d object) { d["hostname"] = "west" }},
		"uplink":            {"LinkConfig/uplink0", func(d object) { d["up"] = false }},
		"mtu":               {wg, func(d object) { d["mtu"] = 1500 }},
		"private key":       {wg, func(d object) { d["privateKey"] = marker }},
		"peer key":          {wg, func(d object) { members(d, "peers")[0]["publicKey"] = marker }},
		"extra peer":        {wg, func(d object) { d["peers"] = append(list(d, "peers"), list(d, "peers")[0]) }},
		"route source":      {wg, func(d object) { members(d, "routes")[0]["source"] = "192.0.2.10" }},
		"route destination": {wg, func(d object) { members(d, "routes")[0]["destination"] = "0.0.0.0/0" }},
		"admin":             {rule + "apid", func(d object) { members(d, "ingress")[0]["subnet"] = "0.0.0.0/0" }},
		"extra grant":       {rule + "trustd", func(d object) { d["other"] = true }},
		"broad UDP":         {rule + "wireguard", func(d object) { members(d, "ingress")[0]["subnet"] = "198.51.100.0/24" }},
		"extra port":        {rule + "overlay", func(d object) { d["portSelector"].(object)["ports"] = []int{4789, 50000} }},
		"missing ingress":   {rule + "kube-api", func(d object) { delete(d, "ingress") }},
	})
	west := initialPayload(t, f, secrets)
	f.enroll(t, "east")
	prior := checkedPeerPlan(t, f, "west", secrets, west)
	check("west", west, prior.Payload, map[string]edit{
		"endpoint swap": {wg, func(d object) { members(d, "peers")[0]["endpoint"] = "192.0.2.11:51820" }},
		"hub key":       {wg, func(d object) { members(d, "peers")[0]["publicKey"] = f.c.Tunnel.Peers["east"].PublicKey }},
		"extra address": {wg, func(d object) {
			p := members(d, "peers")[0]
			p["allowedIPs"] = append(list(p, "allowedIPs"), "0.0.0.0/0")
		}},
		"worker admin": {rule + "apid", func(d object) { members(d, "ingress")[0]["subnet"] = f.c.NodeAddress("east") + "/32" }},
	})
}

func TestReachableWorkerAndExternalReturnRoutes(t *testing.T) {
	f, secrets := peerFixture(t)
	op, err := networking.PublicKey(bytes.Repeat([]byte{25}, 32))
	must(t, err)
	laptop, err := networking.PublicKey(bytes.Repeat([]byte{52}, 32))
	must(t, err)
	tun := f.c.Tunnel
	tun.Operator = &networkplan.WireGuardPeer{PublicKey: op, Address: "10.68.0.254"}
	tun.External = map[string]string{"10.68.0.42": laptop}
	tun.Members = networkplan.Topology{
		"10.68.0.1":  {Address: "10.68.0.1", Endpoint: tun.Endpoint},
		"10.68.0.2":  {Address: "10.68.0.2", Endpoint: "192.0.2.20:51999", Relay: true},
		"10.68.0.3":  {Address: "10.68.0.3"},
		"10.68.0.42": {Address: "10.68.0.42"},
	}
	f.c.Cluster.Network = tun.Name
	f.c.Networks = map[string]networkingapi.Network{"backbone": {Subnet: tun.Subnet}}
	f.c.NetworkMembers = map[string]networkingapi.NetworkMember{"west": {Machine: "west", Network: "backbone", Address: "10.68.0.2"}}
	f.c.ClusterAccess = map[string]networkingapi.ClusterAccess{"west": {Cluster: f.c.Cluster.Name, NetworkMember: "west", APIs: []string{"kubernetes", "talos"}}}
	first := initialPayload(t, f, secrets)
	f.enroll(t, "west")
	plane := checkedPeerPlan(t, f, "beacon", secrets, first)
	if !bytes.Contains(plane.Payload, []byte("chomage-access-talos")) || bytes.Contains(plane.Payload, []byte("chomage-access-kubernetes")) {
		t.Fatal("only Talos needs an explicit rule for a worker")
	}
	west := initialPayload(t, f, secrets)
	f.enroll(t, "east")
	checkedPeerPlan(t, f, "beacon", secrets, plane.Payload)
	checkedPeerPlan(t, f, "west", secrets, west)
	east := initialPayload(t, f, secrets)
	docs, err := configDocuments(east)
	must(t, err)
	peers := members(docs[wgID], "peers")
	if len(peers) != 2 || text(peers[1], "endpoint") != "192.0.2.20:51999" || !stringsMatch(list(peers[1], "allowedIPs"), []string{"10.68.0.2/32", "10.68.0.42/32"}) {
		t.Fatal("expected a direct path to both endpoints and laptop return route through west")
	}
	if len(list(docs[udpID], "ingress")) != 2 || len(list(docs["NetworkRuleConfig/chomage-overlay"], "ingress")) != 2 {
		t.Fatal("unexpected cluster ingress")
	}
	// Removing the external client must also remove its indirect route
	// from east, preserving the direct path to both reachable nodes.
	_, active, err := f.c.JoinNetworks()
	must(t, err)
	prior, err := networking.Plan(active.Tunnel, "east")
	must(t, err)
	next := *active.Tunnel
	next.External = nil
	active.Tunnel = &next
	updated, err := WithNetworks(east, active, "east", &prior, nil)
	must(t, err)
	defer clear(updated)
	check, err := configDocuments(updated)
	must(t, err)
	if len(list(check[wgID], "routes")) != 2 || len(list(check[wgID], "peers")) != 2 || !stringsMatch(list(members(check[wgID], "peers")[1], "allowedIPs"), []string{"10.68.0.2/32"}) {
		t.Fatal("removing a client changed the direct paths")
	}
	docs, err = configDocuments(west)
	must(t, err)
	if number(docs[wgID], "listenPort") != 51999 || len(list(docs[wgID], "peers")) != 2 || text(members(docs[udpID], "ingress")[0], "subnet") != "0.0.0.0/0" {
		t.Fatal("worker does not listen on its own UDP port")
	}
}

// A single revision introduces a worker, an independent peer and a grant.
// Restart first after the ordinary edit, then after persisting the hub alone.
func TestWorkerWithIndependentNetworkChanges(t *testing.T) {
	f, secrets := peerFixture(t)
	tunnel := f.c.Tunnel
	operator, err := networking.PublicKey(bytes.Repeat([]byte{25}, 32))
	must(t, err)
	tunnel.Operator = &networkplan.WireGuardPeer{PublicKey: operator, Address: "10.68.0.254"}
	tunnel.Members = networkplan.Topology{
		"10.68.0.1": {Address: "10.68.0.1", Endpoint: tunnel.Endpoint, Relay: true},
		"10.68.0.2": {Address: "10.68.0.2"},
	}
	hub := initialPayload(t, f, secrets)
	f.enroll(t, "west")
	f.c.Cluster.Network = tunnel.Name
	f.c.Networks = map[string]networkingapi.Network{"backbone": {Subnet: tunnel.Subnet}}
	f.c.NetworkMembers = map[string]networkingapi.NetworkMember{
		"laptop": {Network: "backbone", Address: "10.68.0.42"},
		"west":   {Network: "backbone", Address: "10.68.0.2", Machine: "west"},
	}
	f.c.ClusterAccess = map[string]networkingapi.ClusterAccess{
		"laptop": {Cluster: f.c.Cluster.Name, NetworkMember: "laptop", APIs: []string{"kubernetes"}},
		"west":   {Cluster: f.c.Cluster.Name, NetworkMember: "west", APIs: []string{"talos"}},
	}
	laptop, err := networking.PublicKey(bytes.Repeat([]byte{52}, 32))
	must(t, err)
	f.c.Tunnel.External = map[string]string{"10.68.0.42": laptop}
	f.c.Tunnel.Members["10.68.0.42"] = f.c.NetworkMembers["laptop"]
	current, extended, err := f.c.JoinNetworks()
	must(t, err)
	old := *current.Tunnel
	old.External = nil
	observed, err := networking.Plan(&old, "beacon")
	must(t, err)
	plan := func(raw []byte) (PeerChange, error) {
		return PlanPeerChange(t.Context(), f.c, "beacon", raw, f.keys["beacon"], secrets, nil)
	}
	if _, err := plan(hub); err == nil {
		t.Fatal("mixed an unrelated grant into a trial")
	}
	independent, err := WithNetworks(hub, current, "beacon", &observed, nil)
	must(t, err)
	defer clear(independent)
	if !bytes.Contains(independent, []byte(laptop)) || !bytes.Contains(independent, []byte("chomage-access-kubernetes")) ||
		bytes.Contains(independent, []byte("chomage-access-talos")) || bytes.Contains(independent, []byte(f.c.Tunnel.Peers["west"].PublicKey)) {
		t.Fatal("independent network edit changed node permissions")
	}
	noop, err := WithNetworks(independent, current, "beacon", nil, nil)
	must(t, err)
	if noop != nil {
		t.Fatal("replayed independent changes")
	}
	foreign := altered(t, independent, "", func(d object) { d["cluster"].(object)["token"] = marker })
	defer clear(foreign)
	if _, err := plan(foreign); err == nil {
		t.Fatal("accepted an unrelated credential change")
	}
	join, err := plan(independent)
	must(t, err)
	defer clear(join.Payload)
	if !bytes.Contains(join.Payload, []byte("chomage-access-talos")) {
		t.Fatal("missing worker grant")
	}
	worker := extended.Tunnel.Peers["west"]
	again, err := ExistingNetworks(join.Payload, current, "beacon", nil, nil, "west", worker)
	must(t, err)
	if again != nil {
		t.Fatal("tried to shrink a prepared network")
	}
	done, err := plan(join.Payload)
	must(t, err)
	if done.Previous != join.Desired || done.Desired != join.Desired || done.Payload != nil {
		t.Fatal("replayed worker admission")
	}
	delete(f.c.ClusterAccess, "laptop")
	revoked, err := ExistingNetworks(join.Payload, current, "beacon", nil, nil, "west", worker)
	must(t, err)
	defer clear(revoked)
	apis, err := ChangedClusterAPIs(join.Payload, revoked)
	must(t, err)
	if !reflect.DeepEqual(apis, []string{networkingapi.KubernetesAPI}) {
		t.Fatal("incorrect ClusterAccess revocation plan", apis)
	}
	if bytes.Contains(revoked, []byte("chomage-access-kubernetes")) || !bytes.Contains(revoked, []byte(worker.PublicKey)) || !bytes.Contains(revoked, []byte("chomage-access-talos")) {
		t.Fatal("revocation damaged prepared worker")
	}
	done, err = plan(revoked)
	must(t, err)
	if done.Payload != nil {
		t.Fatal("prepared worker needed another trial after grant removal")
	}
}

func TestControlPlaneAdmission(t *testing.T) {
	t.Run("listening", func(t *testing.T) { testControlPlaneAdmission(t, "192.0.2.30:51820") })
	t.Run("outbound", func(t *testing.T) { testControlPlaneAdmission(t, "") })
}

func controlPlaneFixture(t *testing.T, eastEndpoint string) (*joinFixture, []byte) {
	t.Helper()
	f, secrets := peerFixture(t)
	op, err := networking.PublicKey(bytes.Repeat([]byte{25}, 32))
	must(t, err)
	tun := f.c.Tunnel
	tun.Operator = &networkplan.WireGuardPeer{PublicKey: op, Address: "10.68.0.254"}
	tun.Members = networkplan.Topology{
		"10.68.0.1": {Address: "10.68.0.1", Machine: "beacon", Endpoint: tun.Endpoint, Relay: true},
		"10.68.0.2": {Address: "10.68.0.2", Machine: "west", Endpoint: "192.0.2.20:51999"},
		"10.68.0.3": {Address: "10.68.0.3", Machine: "east", Endpoint: eastEndpoint},
		"10.68.0.4": {Address: "10.68.0.4", Machine: "ahead"},
	}
	tun.ControlPlanes = map[string]bool{"beacon": true, "west": true, "east": true}
	return f, secrets
}

func testControlPlaneAdmission(t *testing.T, eastEndpoint string) {
	f, secrets := controlPlaneFixture(t, eastEndpoint)
	tun := f.c.Tunnel
	existing := initialPayload(t, f, secrets)
	f.enroll(t, "ahead")
	existing = checkedPeerPlan(t, f, "beacon", secrets, existing).Payload
	worker := initialPayload(t, f, secrets)
	const issuer = "https://10.68.0.1:6443"
	f.c.Cluster.Trust.ServiceAccountIssuer = issuer
	survivors := map[string][]byte{}
	for _, name := range []string{"west", "east"} {
		f.enroll(t, name)
		m := f.c.Machines[name]
		m.Role = "controlplane"
		f.c.Machines[name] = m
		existing = checkedPeerPlan(t, f, "beacon", secrets, existing).Payload
		worker = checkedPeerPlan(t, f, "ahead", secrets, worker).Payload
		if second := survivors["west"]; second != nil {
			survivors["west"] = checkedPeerPlan(t, f, "west", secrets, second).Payload
		}
		f.c.Cluster.Trust.Pending = instance.Installing
		r, err := InstallationRequest(f.c, f.keys[name])
		must(t, err)
		defer clear(r.NetworkPatch)
		r.Secrets = secrets
		raw, err := Generate(t.Context(), r)
		must(t, err)
		defer clear(raw)
		must(t, VerifySingle(f.c, r.Installer, raw))
		if VerifyWorker(f.c, r.Installer, raw) == nil || r.Endpoint.String() != f.c.NodeAddress(f.c.Tunnel.Hub) || r.Endpoint == r.MeshIP {
			t.Fatal("joined control plane lost its distinct identity or cluster endpoint")
		}
		for _, data := range [][]byte{raw, existing, worker} {
			docs, err := configDocuments(data)
			must(t, err)
			if text(docs["KubeClusterConfig"], "endpoint") != privateAPIURL || docs["StaticHostConfig/10.68.0.4"] != nil {
				t.Fatal("expected only control plane backends")
			}
			for _, id := range f.c.ControlPlanes() {
				if !stringsMatch(list(docs["StaticHostConfig/"+f.c.NodeAddress(id)], "hostnames"), []string{privateAPIHost}) {
					t.Fatal("missing private API backend", id)
				}
			}
		}
		_, after, err := f.c.JoinNetworks()
		must(t, err)
		if name == "east" && eastEndpoint == "" {
			if after.Tunnel.RecoveryEndpoint(name) || bytes.Contains(raw, []byte(tun.Operator.PublicKey)) || bytes.Contains(raw, []byte(tun.Operator.Address+"/32")) {
				t.Fatal("outbound control plane received direct operator access")
			}
			docs, err := configDocuments(raw)
			must(t, err)
			peers := members(docs[wgID], "peers")
			if len(peers) != 2 || text(peers[0], "endpoint") != tun.Endpoint || text(peers[1], "endpoint") != tun.Members["10.68.0.2"].Endpoint {
				t.Fatal("outbound control plane did not initiate both direct tunnels")
			}
			if change, err := WithNetworks(raw, after, name, nil, nil); err != nil || change != nil {
				t.Fatal("unexpected second pass on outbound control plane", err)
			}
		}
		if change, err := WithNetworks(worker, after, "ahead", nil, nil); err != nil || change != nil {
			t.Fatal("unexpected second pass on worker", err)
		}
		for _, data := range [][]byte{existing, survivors["west"], raw} {
			if data == nil {
				continue
			}
			docs, err := configDocuments(data)
			must(t, err)
			if text(docs["KubeServiceAccountConfig"], "issuer", "issuerURL") != issuer {
				t.Fatal("gateway selection changed the service account issuer", name)
			}
		}
		survivors[name] = raw
		// Moving the management client must leave existing hosts' persistent
		// Kubernetes endpoint unchanged during the next admission.
		if after.Tunnel.RecoveryEndpoint(name) {
			f.c.Tunnel.DefaultEndpoint = tun.Endpoint
			f.c.Tunnel.Hub = name
			f.c.Tunnel.Endpoint = tun.Members[r.MeshIP.String()].Endpoint
		}
	}
	t.Run("replacement retains prepared peers", func(t *testing.T) {
		// The old member has been fenced and removed. Its private address
		// and key stay with the same logical machine on new hardware.
		replacement := f.c.Machines["beacon"]
		replacement.Identity.UUID = "e77b629b-4bdb-4026-9448-710d2ad39299"
		replacement.Identity.MAC = "02:00:00:00:00:99"
		f.c.Machines["beacon"] = replacement
		f.c.Cluster.Trust.Joining, f.c.Cluster.Trust.Pending = "beacon", instance.Prepared
		prior, _, err := f.c.JoinNetworks()
		must(t, err)
		survivors["ahead"] = worker
		for host, raw := range survivors {
			out, err := ExistingNetworks(raw, prior, host, nil, nil, "beacon", tun.Peers["beacon"])
			defer clear(out)
			if err != nil || out != nil {
				t.Fatal(host, "lost a retained control plane peer", err)
			}
			plan, err := PlanPeerChange(t.Context(), f.c, host, raw, f.keys[host], secrets, nil)
			defer clear(plan.Payload)
			if err != nil || plan.Previous == ([32]byte{}) || plan.Previous != plan.Desired || plan.Payload != nil {
				t.Fatal(host, "requested a redundant peer change", err)
			}
		}
	})
}
