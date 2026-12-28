package talosenrollment

import (
	"bytes"
	"crypto/x509"
	"encoding/base64"
	"net/netip"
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
	"github.com/theking90000/chomage/packages/network"
	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/packages/resources/server"
	"github.com/theking90000/chomage/packages/talos"
	"github.com/theking90000/chomage/packages/talosenrollment/internal/debian"
)

// Exercise the boundary between two native Talos configurations. Only the
// permanent one may contain cluster material or an installation directive.
func TestEnrollmentConfiguration(t *testing.T) {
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
	root := server.WithChild(credentials.WithIdentities(t.Context(), id), compose.Group{talos.New(), credentials.New(), &reader})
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
	_, peer, err := temporaryKey()
	check(err)
	create("chomage.dev", "clusters", "Cluster", "harbor", object{"id": "2Q5PVnBhK8c9r3qWJv8E5cRXywOTKlLjjDQ8Zuwc7vU=", "secret": "secret", "trustdToken": "token", "talosCA": "ca"})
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
	worker, err := target.installConfig(ctx, f)
	check(err)
	docs, err := parse(worker)
	check(err)
	machine := child(docs.find("", ""), "machine")
	if text(machine, "type") != "worker" || text(child(machine, "ca"), "key") != "" {
		t.Fatal("worker role or CA material changed during enrollment")
	}
	auth, err := talos.ClientTLS(ctx, target.Configuration, target.node.Address, 3*time.Minute)
	check(err)
	leaf := auth.Certificates[0].Leaf
	_, err = leaf.Verify(x509.VerifyOptions{Roots: auth.RootCAs, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
	check(err)
	if !sameCA(target.config, auth.RootCAs) || leaf.NotAfter.Sub(leaf.NotBefore) != 3*time.Minute {
		t.Fatal("wrong client issuer or lifetime")
	}

	create("talos.chomage.dev", "talosconfigurations", "TalosConfiguration", "os", object{"type": "controlplane", "cluster": "harbor"})
	target.Configuration = "os"
	target.config, err = talos.Current(ctx, target.Configuration)
	check(err)
	temp, n, err := target.maintenanceConfig(f)
	check(err)
	defer clear(n.key)
	for _, value := range [][]byte{key, n.key, []byte("UnattendedInstallConfig"), []byte("DiscoveryIdentityConfig"), []byte("machine:")} {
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

	// An additive live edit must yield the same documents as a new install.
	_, added, err := temporaryKey()
	check(err)
	target.node.Topology.Peers = append(target.node.Topology.Peers, network.Peer{
		PublicKey: added, Endpoint: "192.0.2.3:51820", AllowedIPs: []string{"10.68.0.3/32"},
	})
	change, err = target.compare(ctx, o)
	check(err)
	fresh, err := target.installConfig(ctx, f)
	check(err)
	if !bytes.Equal(change, fresh) {
		t.Fatal("live edit and fresh configuration disagree")
	}
}
