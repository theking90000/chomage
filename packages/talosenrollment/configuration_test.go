package talosenrollment

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	talosx509 "github.com/siderolabs/crypto/x509"
	"go.yaml.in/yaml/v4"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/credentials"
	"github.com/theking90000/chomage/packages/cryptography"
	"github.com/theking90000/chomage/packages/machine"
	"github.com/theking90000/chomage/packages/network"
	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/packages/resources/server"
	"github.com/theking90000/chomage/packages/talos"
	"github.com/theking90000/chomage/packages/talosenrollment/internal/debian"
)

// Exercise the boundary between two native Talos configurations. Only the
// permanent one may contain cluster material or an installation directive.
func TestEnrollmentConfiguration(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	id, err := age.GenerateHybridIdentity()
	check(err)
	var host server.Reconciler
	defer host.Destroy()
	var reader observer
	root := server.WithChild(credentials.WithIdentities(t.Context(), id), compose.Group{
		talos.New(), credentials.New(), machine.New(), network.New(), resources.Definitions(definitions), &reader,
	})
	_, err = host.Reconcile(root)
	check(err)
	ctx := reader.ctx
	api, err := resources.ClientFromContext(ctx)
	check(err)
	create := func(group, resource, kind, name string, spec object) {
		t.Helper()
		gvr := schema.GroupVersionResource{Group: group, Version: "v1", Resource: resource}
		_, err := api.Resource(gvr).Create(ctx, &unstructured.Unstructured{Object: object{
			"apiVersion": gvr.GroupVersion().String(), "kind": kind, "metadata": object{"name": name}, "spec": spec,
		}}, metav1.CreateOptions{})
		check(err)
	}
	secret := func(name string, value []byte) {
		sealed, err := cryptography.Encrypt(value, id.Recipient())
		check(err)
		create("credentials.chomage.dev", "credentials", "Credential", name, object{"encrypted": base64.StdEncoding.EncodeToString(sealed)})
	}
	ca, err := talosx509.NewSelfSignedCertificateAuthority()
	check(err)
	pair, err := yaml.Dump(talosx509.NewCertificateAndKeyFromCertificateAuthority(ca))
	check(err)
	secret("ca", pair)
	secret("token", []byte("abcdef.0123456789abcdef"))
	secret("secret", base64.StdEncoding.AppendEncode(nil, bytes.Repeat([]byte{1}, 32)))
	key, pub, err := temporaryKey()
	check(err)
	secret("node-key", key)
	laptopKey, peer, err := temporaryKey()
	check(err)
	secret("laptop-key", laptopKey)
	create("chomage.dev", "clusters", "Cluster", "harbor", object{"id": "2Q5PVnBhK8c9r3qWJv8E5cRXywOTKlLjjDQ8Zuwc7vU=", "secret": "secret", "trustdToken": "token", "talosCA": "ca", "accessFrom": "laptop"})
	var target target
	target.Machine, target.Configuration = "beacon", "worker"
	subnet := netip.MustParsePrefix("10.68.0.0/24")
	target.node = network.View{Subnet: subnet, Member: network.Member{Address: "10.68.0.1", Key: "node-key", PublicKey: pub, Endpoint: "192.0.2.1:51820"},
		Topology: network.Topology{Address: "10.68.0.1/32", Peers: []network.Peer{{PublicKey: peer, AllowedIPs: []string{"10.68.0.2/32"}}}}}
	target.from = network.View{Subnet: subnet, Member: network.Member{Address: "10.68.0.2", PublicKey: peer}, Topology: network.Topology{Address: "10.68.0.2/32"}}
	// A worker can be the only declared machine. Its installer must never
	// receive the signing key used to issue the caller's client certificate.
	const mac = "02:00:00:00:00:01"
	f := debian.Facts{Arch: "amd64", SSHPeerIPv4: "192.0.2.2", Identity: debian.Identity{Disk: "/dev/vda", MAC: mac}, Link: debian.Link{MAC: mac}}
	create("talos.chomage.dev", "talosconfigurations", "TalosConfiguration", "worker", object{"type": "worker", "cluster": "harbor"})
	target.config, err = talos.Current(ctx, target.Configuration)
	check(err)
	checkDiscovery := func(data []byte) {
		t.Helper()
		docs, err := parse(data)
		check(err)
		if text(docs.find("DiscoveryServiceConfig", "default"), "endpoint") != "https://discovery.talos.dev/" ||
			docs.find("DiscoveryIdentityConfig", "") == nil || docs.find("StaticEndpointsConfig", "") != nil {
			t.Fatal("expected automatic Talos discovery with the cluster identity")
		}
	}
	checkDiscovery(target.config)
	worker, err := target.installConfig(ctx, f)
	check(err)
	docs, err := parse(worker)
	check(err)
	machine := child(docs.find("", ""), "machine")
	if text(machine, "type") != "worker" || text(child(machine, "ca"), "key") != "" ||
		child(machine, "features")["trustdCheckExtKeyUsage"] != true {
		t.Fatal("worker role or CA material changed during enrollment")
	}
	// Talos 1.15 backdates NotBefore to account for clock skew. The requested
	// lifetime determines expiry relative to the time of issuance.
	const lifetime = 3 * time.Minute
	earliest := time.Now().Add(lifetime).Truncate(time.Second)
	auth, err := talos.ClientTLS(ctx, target.Configuration, target.node.Address, lifetime)
	check(err)
	leaf := auth.Certificates[0].Leaf
	_, err = leaf.Verify(x509.VerifyOptions{Roots: auth.RootCAs, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
	check(err)
	if !sameCA(target.config, auth.RootCAs) || leaf.NotAfter.Before(earliest) || leaf.NotAfter.After(time.Now().Add(lifetime)) {
		t.Fatal("wrong client issuer or lifetime")
	}

	create("talos.chomage.dev", "talosconfigurations", "TalosConfiguration", "os", object{"type": "controlplane", "cluster": "harbor"})
	target.Configuration = "os"
	target.config, err = talos.Current(ctx, target.Configuration)
	check(err)
	checkDiscovery(target.config)
	temp, n, err := target.maintenanceConfig(ctx, f, nil)
	check(err)
	defer clear(n.key)
	for _, value := range [][]byte{key, n.key, []byte("UnattendedInstallConfig"), []byte("DiscoveryIdentityConfig"), []byte("DiscoveryServiceConfig"), []byte("machine:")} {
		if bytes.Contains(temp, value) {
			t.Fatal("leaked install data into GRUB")
		}
	}
	data, err := target.installConfig(ctx, f)
	check(err)
	prefix := netip.MustParsePrefix("10.68.0.2/32")
	o := &talos.Observation{
		Active: data, Arch: f.Arch, SystemDisk: f.Identity.Disk, Hostname: "beacon", MachineType: "controlplane",
		Links: map[string]talos.Link{
			"eth0": {Physical: true, Up: true, MAC: mac, Index: 1, State: "up", Alias: "uplink0"},
			"wg0": {Kind: "wireguard", Type: "nohdr", State: "unknown", Flags: "UP,POINTTOPOINT,RUNNING,NOARP,LOWER_UP",
				Index: 2, MTU: mtu, PublicKey: pub, ListenPort: 51820, Peers: []talos.Peer{{PublicKey: peer, AllowedIPs: []netip.Prefix{prefix}}}},
		},
		Addresses: []talos.Address{{Link: "wg0", Index: 2, Prefix: netip.MustParsePrefix(target.node.Topology.Address), Scope: "global", Flags: "permanent"}},
		Routes: []talos.Route{{Link: "wg0", Index: 2, Destination: prefix, Source: netip.MustParseAddr(target.node.Address),
			Table: "main", Type: "unicast", Scope: "link", Protocol: "static", Priority: 1024}},
	}
	change, err := target.compare(ctx, o)
	check(err)
	if change != nil {
		t.Fatal("freshly rendered installation requires a write")
	}

	// A matching stored configuration must not hide live drift or provoke
	// a rewrite. A passive peer may learn an endpoint but sends no keepalives.
	live := &o.Links["wg0"].Peers[0]
	live.Endpoint = "192.0.2.2:51999"
	_, err = target.compare(ctx, o)
	check(err)
	live.Keepalive = 25 * time.Second
	if edit, err := target.compare(ctx, o); edit != nil || err == nil || !strings.Contains(err.Error(), "wg0 peer for 10.68.0.2/32: persistent keepalive: expected 0s, observed 25s") {
		t.Fatalf("expected live keepalive diagnostic without write, got %v", err)
	}
	removed := target
	removed.node.Topology.Peers = nil
	if edit, err := removed.compare(ctx, o); edit != nil || err == nil || !strings.Contains(err.Error(), "confirmed withdrawal") {
		t.Fatalf("expected withdrawal guard despite live drift, got %v", err)
	}

	// Use a real publication to distinguish a second control plane, a worker,
	// an ordinary network member, the operator and a node of another cluster.
	create("talos.chomage.dev", "talosconfigurations", "TalosConfiguration", "other", object{"type": "controlplane", "cluster": "other"})
	create("networking.chomage.dev", "networks", "Network", "backbone", object{"subnet": subnet.String()})
	for i, name := range []string{"node", "laptop", "second", "compute", "client", "unrelated"} {
		if i >= 2 {
			k, _, err := temporaryKey()
			check(err)
			secret(name+"-key", k)
		}
		spec := object{"network": "backbone", "key": name + "-key", "address": fmt.Sprintf("10.68.0.%d", i+1)}
		if name == "node" {
			spec["relay"] = true
		}
		if name != "laptop" && name != "compute" {
			spec["endpoint"] = fmt.Sprintf("192.0.2.%d:51820", i+1)
		}
		create("networking.chomage.dev", "networkmembers", "NetworkMember", name, spec)
	}
	for name, config := range map[string]string{"node": "os", "second": "os", "compute": "worker", "unrelated": "other"} {
		want := object{"member": name}
		hostName := name
		if name == "node" {
			hostName = "beacon"
		}
		create("chomage.dev", "machines", "Machine", hostName, object{})
		create("talos.chomage.dev", "talosenrollments", "TalosEnrollment", name, object{
			"machine": hostName, "network": want, "configuration": config,
		})
	}
	_, err = host.Reconcile(root)
	check(err)
	all, err := inventory(ctx, api)
	check(err)
	for _, r := range all {
		if r.name == "node" {
			current, err := r.resolve(ctx, all)
			check(err)
			target = *current
		}
	}
	if target.accessFrom != "laptop" || target.ingress.incomplete || len(target.ingress.roles) != 2 {
		t.Fatal("unexpected cluster ingress membership")
	}
	// A competing route must still prevent an edit.
	o.Routes[0].Link = "eth0"
	if edit, err := target.compare(ctx, o); edit != nil || err == nil || !strings.Contains(err.Error(), "conflicting live WireGuard route") {
		t.Fatalf("expected route conflict before edit, got %v", err)
	}
	o.Routes[0].Link = "wg0"
	// The stale keepalive must not prevent an additive edit.
	change, err = target.compare(ctx, o)
	check(err)
	fresh, err := target.installConfig(ctx, f)
	check(err)
	if !bytes.Equal(change, fresh) {
		t.Fatal("live edit and fresh configuration disagree")
	}
	o.Active = change
	if edit, err := target.compare(ctx, o); edit != nil || err == nil || !strings.Contains(err.Error(), "wg0 peer count") {
		t.Fatalf("expected to wait for live peers after write, got %v", err)
	}
	t.Run("relayed maintenance", func(t *testing.T) {
		if direct, err := target.relayForBoot(ctx, all); err != nil || direct != nil {
			t.Fatalf("direct target has dependency: %v", err)
		}
		for _, req := range all {
			if req.name != "compute" {
				continue
			}
			guest, err := req.resolve(ctx, all)
			if err != nil {
				t.Fatal(err)
			}
			defer clear(guest.config)
			relay, err := guest.relayForBoot(ctx, all)
			if err != nil || relay == nil || relay.Machine != "beacon" {
				t.Fatalf("missing inferred relay: %v", err)
			}
			defer clear(relay.config)
			if _, err := guest.relayForBoot(ctx, nil); err == nil {
				t.Fatal("missing relay enrollment accepted")
			}
			if _, _, err := guest.maintenanceConfig(ctx, f, nil); err == nil {
				t.Fatal("outbound guest accepted without relay")
			}
			f := f
			f.GuestAddress, f.Link.Gateway, f.Link.PrefixLength = "192.0.2.3", "192.0.2.1", 24
			overlap := f
			overlap.GuestAddress = maintenanceGuest
			if _, _, err := guest.maintenanceConfig(ctx, overlap, relay); err == nil {
				t.Fatal("overlapping maintenance subnet accepted")
			}
			payload, n, err := guest.maintenanceConfig(ctx, f, relay)
			if err != nil {
				t.Fatal(err)
			}
			defer clear(n.key)
			defer clear(payload)
			guestKey, err := privateKey(ctx, guest.node)
			if err != nil {
				t.Fatal(err)
			}
			defer clear(guestKey)
			for _, forbidden := range [][]byte{key, laptopKey, n.key, []byte("machine:"), []byte("UnattendedInstallConfig")} {
				if bytes.Contains(payload, forbidden) {
					t.Fatal("unexpected key or installation directive in relay handoff")
				}
			}
			guestDocs, err := parse(payload)
			if err != nil || guestDocs.find("WireguardConfig", "wg1") == nil || guestDocs.find("WireguardConfig", "wg0") == nil {
				t.Fatalf("missing transport: %v", err)
			}
			carrier := guestDocs.find("WireguardConfig", "wg0")
			if text(carrier, "privateKey") != string(bytes.TrimSpace(guestKey)) || !n.relayed {
				t.Fatal("missing node identity")
			}
			peers := list(carrier, "peers")
			if len(peers) != 1 || text(peers[0].(object), "publicKey") != relay.node.PublicKey || text(peers[0].(object), "endpoint") != relay.node.Endpoint {
				t.Fatal("wrong relay peer")
			}
			if n.from.Topology.Peers[0].Endpoint != "10.68.0.4:51821" {
				t.Fatal("expected declared guest address")
			}
			apiRule := guestDocs.find("NetworkRuleConfig", "chomage-talos")
			if !reflect.DeepEqual(apiRule, rule("chomage-talos", "tcp", []any{object{"subnet": maintenanceClient + "/32"}}, apiPort)) {
				t.Fatal("maintenance API must require the inner tunnel")
			}

			return
		}
		t.Fatal("missing guest enrollment")
	})
	docs, err = parse(fresh)
	check(err)
	cp, workerIP := object{"subnet": "10.68.0.3/32"}, object{"subnet": "10.68.0.4/32"}
	for _, want := range []object{
		rule(trustRule, "tcp", []any{cp, workerIP}, 50001),
		rule(etcdRule, "tcp", []any{cp}, 2379, 2380),
		rule(kubeRule, "tcp", []any{object{"subnet": "10.68.0.2/32"}, cp, workerIP,
			object{"subnet": "10.68.0.5/32"}, object{"subnet": "10.68.0.6/32"}}, 6443),
	} {
		name := text(want, "name")
		if !reflect.DeepEqual(docs.find("NetworkRuleConfig", name), want) {
			t.Fatalf("incorrect sources or ports for %s", name)
		}
		if bytes.Contains(worker, []byte(name)) || bytes.Contains(temp, []byte(name)) {
			t.Fatalf("unexpected %s on worker or maintenance", name)
		}
	}
	base, err := parse(target.config)
	check(err)
	_, changed, err := target.ingress.reconcile(docs, base, target.node)
	check(err)
	if changed {
		t.Fatal("matching firewall required another write")
	}
	target.ingress.roles["10.68.0.3/32"] = "worker"
	updated, changed, err := target.ingress.reconcile(docs, base, target.node)
	check(err)
	if !changed || updated.find("NetworkRuleConfig", etcdRule) != nil {
		t.Fatal("stale etcd access after role change")
	}
}

func TestInstalledControlPlaneScheduling(t *testing.T) {
	const key = "node-role.kubernetes.io/control-plane"
	var host target
	host.selection.Type = "controlplane"
	node := doc("KubeNodeConfig", object{"taints": object{key: "NoSchedule"}})
	allowed := doc("KubeNodeConfig", object{})
	dedicated := doc("KubeNodeConfig", object{"taints": object{key: "NoSchedule"}})
	if _, changed, err := host.reconcileComponents(documents{node}, documents{allowed}); err != nil || !changed || !reflect.DeepEqual(node, allowed) {
		t.Fatal("old control-plane configuration did not converge to the new default")
	}
	node["taints"] = object{"other": "NoExecute"}
	for _, want := range []object{dedicated, allowed} {
		for _, change := range []bool{true, false} {
			_, changed, err := host.reconcileComponents(documents{node}, documents{want})
			if err != nil || changed != change || child(node, "taints")[key] != child(want, "taints")[key] ||
				text(child(node, "taints"), "other") != "NoExecute" {
				t.Fatalf("unexpected taints %v, changed %v, error %v", node["taints"], changed, err)
			}
		}
	}
}

func TestPodAccessToKubernetesAPI(t *testing.T) {
	node := network.View{Topology: network.Topology{Peers: []network.Peer{{AllowedIPs: []string{"10.68.0.2/32"}}}}}
	ingress := clusterIngress{roles: map[string]string{"10.68.0.2/32": "controlplane"}}
	machine := object{"type": "controlplane"}
	base := documents{object{"machine": machine}, doc("KubeNetworkConfig", object{
		"podSubnets":     []any{"10.244.0.0/16", "fd00:244::/56"},
		"serviceSubnets": []any{"10.96.0.0/12", "fd00:96::/112"},
	})}
	// The installed rule previously contained only the routed WireGuard peer.
	old := ingress.rules(base[:1], node)
	fresh := ingress.rules(base, node)
	want := rule(kubeRule, "tcp", []any{
		object{"subnet": "10.68.0.2/32"}, object{"subnet": "10.244.0.0/16"}, object{"subnet": "fd00:244::/56"},
	}, 6443)
	if !reflect.DeepEqual(fresh.find("NetworkRuleConfig", kubeRule), want) {
		t.Fatal("expected only routed members and declared pod subnets on TCP 6443")
	}
	updated, changed, err := ingress.reconcile(old, base, node)
	if err != nil || !changed || !reflect.DeepEqual(updated, fresh) {
		t.Fatalf("live rule did not match a fresh install: %v", err)
	}
	if _, changed, err := ingress.reconcile(updated, base, node); err != nil || changed {
		t.Fatalf("matching pod ingress required another edit: %v", err)
	}
	machine["type"] = "worker"
	if ingress.rules(base, node).find("NetworkRuleConfig", kubeRule) != nil {
		t.Fatal("worker received a Kubernetes API rule")
	}
}

func TestWireGuardPeerDiagnostics(t *testing.T) {
	const key = "key-material"
	const ip = "10.68.0.2/32"
	want := []network.Peer{{PublicKey: key, Endpoint: "192.0.2.2:51820", AllowedIPs: []string{ip}}}
	peer := talos.Peer{PublicKey: key, Endpoint: want[0].Endpoint, AllowedIPs: []netip.Prefix{netip.MustParsePrefix(ip)}, Keepalive: 25 * time.Second}
	if err := checkPeers([]talos.Peer{peer}, want); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		change  func(*talos.Peer)
		message string
	}{
		{func(p *talos.Peer) { p.Preshared = true }, "unexpected preshared key"},
		{func(p *talos.Peer) { p.Endpoint = "192.0.2.3:51820" }, `endpoint: expected 192.0.2.2:51820, observed "192.0.2.3:51820"`},
		{func(p *talos.Peer) { p.AllowedIPs = nil }, "allowed IP count: expected 1, observed 0"},
		{func(p *talos.Peer) { p.Keepalive = 0 }, "persistent keepalive: expected 25s, observed 0s"},
	} {
		actual := peer
		tc.change(&actual)
		err := checkPeers([]talos.Peer{actual}, want)
		if err == nil || !strings.Contains(err.Error(), ip) || !strings.Contains(err.Error(), tc.message) || strings.Contains(err.Error(), key) {
			t.Errorf("expected %q without keys, got %v", tc.message, err)
		}
	}
}

func TestMaintenanceCertificatePin(t *testing.T) {
	var n bootNetwork
	if n.verify(tls.ConnectionState{}) == nil {
		t.Fatal("missing certificate accepted")
	}
	cs := tls.ConnectionState{PeerCertificates: []*x509.Certificate{{Raw: []byte("first")}}}
	if n.verify(cs) != nil || n.verify(cs) != nil {
		t.Fatal("stable certificate rejected")
	}
	cs.PeerCertificates[0].Raw[0] = 'X'
	if n.verify(cs) == nil {
		t.Fatal("changed certificate accepted")
	}
}
