package talosconfig

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"golang.org/x/crypto/ssh"
	"maps"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/versions"
	"github.com/theking90000/chomage/infrastructure/networking"
)

const systemUID = "9d1c26df-b04f-4e16-adf5-5bcfaf045d1f"

type joinFixture struct {
	c    instance.Config
	keys map[string][]byte
}

func queued(t *testing.T) *joinFixture {
	t.Helper()
	f := &joinFixture{keys: map[string][]byte{}}
	f.c = instance.Config{
		Cluster: instance.Cluster{Name: "synthetic", Talos: versions.Talos, Kubernetes: versions.Kubernetes, Flux: versions.Flux,
			Trust: instance.Trust{TalosCA: "sha256:" + strings.Repeat("a", 64), KubernetesCA: "sha256:" + strings.Repeat("b", 64), Pending: instance.Prepared}},
		GitOps: &coreapi.GitOps{Repository: "ssh://git@github.com/synthetic/example.git", Branch: "main"},
		Tunnel: &networkplan.ResolvedNetwork{Name: "backbone", Hub: "beacon", Endpoint: "192.0.2.10:51820", Subnet: "10.68.0.0/24", Peers: map[string]networkplan.WireGuardPeer{}},
		Machines: map[string]coreapi.Machine{
			"beacon": {Role: "controlplane", Address: "192.0.2.10"},
			"west":   {Role: "worker", Address: "192.168.10.11"},
			"east":   {Role: "worker", Address: "192.168.10.12"},
			"ahead":  {Role: "worker", Address: "192.168.10.13"},
		},
	}
	op, err := networking.PublicKey(bytes.Repeat([]byte{25}, 32))
	must(t, err)
	f.c.Tunnel.Operator = &networkplan.WireGuardPeer{Address: "10.68.0.254", PublicKey: op}
	f.c.Tunnel.Members = networkplan.Topology{
		"10.68.0.1": {Address: "10.68.0.1", Machine: "beacon", Endpoint: f.c.Tunnel.Endpoint, Relay: true},
		"10.68.0.2": {Address: "10.68.0.2", Machine: "west"},
		"10.68.0.3": {Address: "10.68.0.3", Machine: "east"},
		"10.68.0.4": {Address: "10.68.0.4", Machine: "ahead"},
	}
	f.enroll(t, "beacon")
	return f
}

func (f *joinFixture) enroll(t *testing.T, name string) {
	t.Helper()
	k := make([]byte, 32)
	rand.Read(k)
	t.Cleanup(func() { clear(k) })
	f.keys[name] = k
	key, err := networking.PublicKey(k)
	must(t, err)
	address := map[string]string{"beacon": "10.68.0.1", "west": "10.68.0.2", "east": "10.68.0.3", "ahead": "10.68.0.4"}[name]
	f.c.Tunnel = f.c.Tunnel.WithPreparedPeer(name, networkplan.WireGuardPeer{Address: address, PublicKey: key})
	host, _, err := ed25519.GenerateKey(nil)
	must(t, err)
	public, err := ssh.NewPublicKey(host)
	must(t, err)
	i := len(f.c.Tunnel.Peers)
	m := f.c.Machines[name]
	m.Arch, m.Firmware, m.Hostname = "amd64", "bios", name
	m.Identity = coreapi.Identity{UUID: fmt.Sprintf("59e927e5-2450-46c9-8682-07af5d6e0fd%d", i),
		MAC: fmt.Sprintf("02:00:00:00:00:%02x", i), Disk: "/dev/vda", Bytes: 16 << 30}
	m.Provisioning = &coreapi.Provisioning{Address: m.Address, User: "debian", HostKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(public))),
		Link: "ens3", AdminIPv4: "203.0.113.8/32"}
	if name != f.c.Tunnel.Hub {
		m.Provisioning.Link, m.Provisioning.AdminIPv4 = "eth0", "192.168.10.1/32"
		f.c.Cluster.Trust.SystemUID, f.c.Cluster.Trust.Joining, f.c.Cluster.Trust.Pending = systemUID, name, instance.Prepared
	}
	if name == "east" {
		m.Arch, m.Firmware, m.Identity.Disk = "arm64", "uefi", "/dev/nvme0n1"
	}
	f.c.Machines[name] = m
	must(t, f.c.ValidateCredentials())
}

func TestTunnelMeshEnrolledMembers(t *testing.T) {
	f := queued(t)
	verify := func(nodes int) {
		t.Helper()
		mesh, err := TunnelMesh(f.c)
		must(t, err)
		projected, err := TunnelMesh(f.c.Enrolled())
		must(t, err)
		if !reflect.DeepEqual(mesh, projected) || len(f.c.Machines) != 4 || len(mesh.Nodes) != nodes ||
			mesh.Hub != "beacon" || !mesh.AdminAPI || !mesh.Nodes["beacon"].ControlPlane ||
			!slices.Equal(mesh.AdminCIDRs, []netip.Prefix{cidr("10.68.0.254/32")}) ||
			!slices.Equal(mesh.PodCIDRs, []netip.Prefix{pods}) || len(mesh.TransportCIDRs) != 0 {
			t.Fatal("wrong tunnel membership, administrator or transport sources")
		}
		for name, n := range mesh.Nodes {
			if n.Tunnel.String() != f.c.NodeAddress(name) || n.ControlPlane != (name == mesh.Hub) ||
				n.Link != f.c.Machines[name].Provisioning.Link || !n.DHCP4 || n.PublicKey != f.c.Tunnel.Peers[name].PublicKey {
				t.Fatal("unbound tunnel identity")
			}
		}
	}
	verify(1)
	first, err := InstallationRequest(f.c, f.keys["beacon"])
	clear(first.NetworkPatch)
	must(t, err)
	if first.Role != "controlplane" || first.Hostname != "beacon" || first.NodeCount != 1 || first.Endpoint != ip("10.68.0.1") || !slices.Equal(first.sans(), []string{"10.68.0.1"}) {
		t.Fatal("waiting declarations displaced the hub")
	}
	f.c.Cluster.Trust.SystemUID, f.c.Cluster.Trust.Pending = systemUID, ""
	verify(1)
	f.enroll(t, "west")
	verify(2)
	f.enroll(t, "east")
	verify(3)
	f.enroll(t, "ahead")
	f.c.Cluster.Trust.Joining, f.c.Cluster.Trust.Pending = "", ""
	must(t, f.c.Validate())
	verify(4)
}

func TestAMD64UEFIWorker(t *testing.T) {
	f := queued(t)
	f.enroll(t, "west")
	m := f.c.Machines["west"]
	m.Firmware = "uefi"
	f.c.Machines["west"] = m
	r, err := WorkerRequest(f.c, f.keys["west"])
	must(t, err)
	clear(r.NetworkPatch)
}

func TestWorkerRequestTargets(t *testing.T) {
	f := queued(t)
	f.enroll(t, "west")
	for _, stage := range []string{instance.Prepared, instance.Installing} {
		f.c.Cluster.Trust.Pending = stage
		r, err := WorkerRequest(f.c, f.keys["west"])
		must(t, err)
		clear(r.NetworkPatch)
		if _, err := InstallationRequest(f.c, f.keys["beacon"]); err == nil {
			t.Fatal("worker request reissued a hub configuration")
		}
	}
	for _, key := range [][]byte{nil, f.keys["beacon"], f.keys["west"][:31]} {
		if _, err := WorkerRequest(f.c, key); err == nil {
			t.Fatal("accepted incorrect tunnel scalar")
		}
	}
	for name, edit := range map[string]func(*instance.Config){
		"no hub pin":       func(c *instance.Config) { m := c.Machines["beacon"]; m.Provisioning = nil; c.Machines["beacon"] = m },
		"no worker pin":    func(c *instance.Config) { m := c.Machines["west"]; m.Provisioning = nil; c.Machines["west"] = m },
		"no UID":           func(c *instance.Config) { c.Cluster.Trust.SystemUID = "" },
		"wrong worker":     func(c *instance.Config) { c.Cluster.Trust.Joining = "ahead" },
		"etcd stage":       func(c *instance.Config) { c.Cluster.Trust.Pending = instance.StartingEtcd },
		"already bound":    func(c *instance.Config) { c.Cluster.Trust.Pending, c.Cluster.Trust.Joining = "", "" },
		"no tunnel":        func(c *instance.Config) { c.Tunnel = nil },
		"wrong release":    func(c *instance.Config) { c.Cluster.Talos = "v1.14.7" },
		"wrong Kubernetes": func(c *instance.Config) { c.Cluster.Kubernetes = "v1.36.3" },
		"wrong Flux":       func(c *instance.Config) { c.Cluster.Flux = "v2.10.1" },
		"waiting collision": func(c *instance.Config) {
			m := c.Machines["ahead"]
			m.Provisioning = &coreapi.Provisioning{Address: c.Machines["west"].Provisioning.Address}
			c.Machines["ahead"] = m
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := f.c
			c.Machines = maps.Clone(f.c.Machines)
			edit(&c)
			if _, err := WorkerRequest(c, f.keys["west"]); err == nil {
				t.Fatal("unverified installation target accepted")
			}
		})
	}
}

func TestNativeWorkerEnrollment(t *testing.T) {
	f := queued(t)
	s := synthetic(t)
	trust, tc, kc, err := InitialClients(t.Context(), s)
	must(t, err)
	clear(tc)
	clear(kc)
	trust.Pending = instance.Installing
	f.c.Cluster.Trust = trust
	hub, err := InstallationRequest(f.c, f.keys["beacon"])
	must(t, err)
	defer clear(hub.NetworkPatch)
	hub.Secrets = s.Secrets
	header, err := Generate(t.Context(), hub)
	must(t, err)
	defer clear(header)
	must(t, VerifySingle(f.c, hub.Installer, header))
	var previous []byte
	for _, name := range []string{"west", "east"} {
		f.enroll(t, name)
		r, err := WorkerRequest(f.c, f.keys[name])
		must(t, err)
		defer clear(r.NetworkPatch)
		r.Secrets = s.Secrets
		raw, err := Generate(t.Context(), r)
		must(t, err)
		defer clear(raw)
		if r.NodeCount != len(f.keys) || r.Role != "worker" || r.Endpoint != hub.MeshIP ||
			r.MeshIP.String() != f.c.NodeAddress(name) || r.AdminIPv4.IsValid() ||
			!slices.Equal(r.sans(), []string{r.MeshIP.String()}) ||
			bytes.Contains(raw, []byte("PRIVATE KEY")) || bytes.Contains(raw, []byte("203.0.113.8/32")) {
			t.Fatal("worker role received incorrect inventory or privileges")
		}
		for owner, key := range f.keys {
			if bytes.Contains(raw, []byte(base64.StdEncoding.EncodeToString(key))) != (owner == name) {
				t.Fatal("worker received a different machine's tunnel key")
			}
		}
		if VerifyWorker(f.c, r.Installer, raw) == nil {
			t.Fatal("preparation authorized dispatch")
		}
		f.c.Cluster.Trust.Pending = instance.Installing
		must(t, VerifyWorker(f.c, r.Installer, raw))
		f.c.Cluster.Trust.Pending = instance.Installing
		must(t, VerifyWorker(f.c.Enrolled(), r.Installer, raw))
		if VerifySingle(f.c, r.Installer, raw) == nil || VerifyWorker(f.c, r.Installer, header) == nil ||
			VerifyWorker(f.c, r.Installer, previous) == nil || VerifyWorker(f.c, s.Installer, raw) == nil {
			t.Fatal("swapped machine, role or installer accepted")
		}
		previous = raw
	}
}

func TestWorkerTransportRejectsTampering(t *testing.T) {
	f := queued(t)
	s := synthetic(t)
	export, err := parseSecrets(s.Secrets)
	must(t, err)
	trust, tc, kc, err := InitialClients(t.Context(), s)
	must(t, err)
	clear(tc)
	clear(kc)
	f.c.Cluster.Trust = trust
	f.enroll(t, "west")
	f.c.Cluster.Trust.Pending = instance.Installing
	r, err := WorkerRequest(f.c, f.keys["west"])
	must(t, err)
	defer clear(r.NetworkPatch)
	r.Secrets = s.Secrets
	raw, err := Generate(t.Context(), r)
	must(t, err)
	defer clear(raw)
	must(t, VerifyWorker(f.c, r.Installer, raw))
	reject := func(t *testing.T, data []byte) {
		t.Helper()
		if err := VerifyWorker(f.c, r.Installer, data); err == nil || strings.Contains(err.Error(), marker) ||
			strings.Contains(err.Error(), export.TrustdInfo.Token) || strings.Contains(err.Error(), export.Certs.OS.Key) {
			t.Fatal("accepted altered worker or reflected credentials")
		}
	}
	for name, tc := range map[string]struct {
		id   string
		edit func(object)
	}{
		"role":                    {"", func(d object) { d["machine"].(object)["type"] = "controlplane" }},
		"worker CA key":           {"", func(d object) { at(d, "machine", "ca").(object)["key"] = export.Certs.OS.Key }},
		"additional trust":        {"", func(d object) { at(d, "machine", "ca").(object)["additional"] = marker }},
		"swapped root":            {"", func(d object) { at(d, "machine", "ca").(object)["crt"] = export.Certs.Etcd.Crt }},
		"hub SAN":                 {"", func(d object) { d["machine"].(object)["certSANs"] = []string{r.Endpoint.String()} }},
		"etcd":                    {"", func(d object) { d["cluster"].(object)["etcd"] = object{} }},
		"token":                   {"", func(d object) { d["cluster"].(object)["token"] = marker }},
		"token reuse":             {"", func(d object) { d["cluster"].(object)["token"] = export.TrustdInfo.Token }},
		"extra root":              {"", func(d object) { d["admin"] = marker }},
		"secret in identity":      {"DiscoveryIdentityConfig", func(d object) { d["clusterSecret"] = export.Certs.OS.Key }},
		"issuer":                  {"KubeAPIServerCAConfig", func(d object) { d["issuingCA"] = object{"key": export.Certs.K8s.Key} }},
		"extra PEM":               {"KubeAPIServerCAConfig", func(d object) { list(d, "acceptedCAs")[0] = list(d, "acceptedCAs")[0].(string) + marker }},
		"extra root CA":           {"KubeAPIServerCAConfig", func(d object) { d["acceptedCAs"] = append(list(d, "acceptedCAs"), marker) }},
		"admin labels":            {"KubeNodeConfig", func(d object) { d["labels"] = object{"node-role.kubernetes.io/control-plane": ""} }},
		"bootstrap role":          {"KubeNodeConfig", func(d object) { d["taints"] = object{"node-role.kubernetes.io/control-plane": "NoSchedule"} }},
		"image source":            {"KubeletConfig", func(d object) { d["image"] = "invalid.example/kubelet:v1.37.1" }},
		"extra credential fields": {"HostnameConfig", func(d object) { d["extra"] = marker }},
		"extra volume":            {"VolumeConfig/EPHEMERAL", func(d object) { d["provisioning"] = object{"wipe": true} }},
		"wrong host":              {"HostnameConfig", func(d object) { d["hostname"] = "east" }},
		"broad MAC selector":      {"LinkAliasConfig/uplink0", func(d object) { d["selector"] = object{"match": "true"} }},
		"wrong uplink":            {"LinkConfig/uplink0", func(d object) { d["name"] = "eth1" }},
		"wrong disk":              {"UnattendedInstallConfig", func(d object) { at(d, "provisioning", "diskSelector").(object)["match"] = "true" }},
		"wrong installer":         {"UnattendedInstallConfig", func(d object) { d["installer"].(object)["image"] = s.Installer }},
		"wipe":                    {"UnattendedInstallConfig", func(d object) { d["provisioning"].(object)["wipe"] = true }},
		"hub private key":         {"WireguardConfig/wg0", func(d object) { d["privateKey"] = base64.StdEncoding.EncodeToString(f.keys["beacon"]) }},
		"hub endpoint":            {"WireguardConfig/wg0", func(d object) { members(d, "peers")[0]["endpoint"] = "192.0.2.11:51820" }},
		"allowed IP":              {"WireguardConfig/wg0", func(d object) { members(d, "peers")[0]["allowedIPs"] = []string{"0.0.0.0/0"} }},
		"public API":              {"NetworkRuleConfig/chomage-apid", func(d object) { d["ingress"] = []object{{"subnet": "203.0.113.8/32"}} }},
	} {
		t.Run(name, func(t *testing.T) { reject(t, altered(t, raw, tc.id, tc.edit)) })
	}
	for _, suffix := range []string{
		"\n# " + export.Certs.OS.Key + "\n",
		"\n---\napiVersion: v1alpha1\nkind: KubeServiceAccountConfig\nissuer: {}\n",
		"\n---\napiVersion: v1alpha1\nkind: DiscoveryServiceConfig\nname: default\n",
	} {
		modified := append(bytes.Clone(raw), suffix...)
		reject(t, modified)
		clear(modified)
	}
	for _, api := range []string{"talos", "kubernetes"} {
		t.Run(api+" trust", func(t *testing.T) {
			c := f.c
			bad := "sha256:" + strings.Repeat("c", 64)
			if api == "talos" {
				c.Cluster.Trust.TalosCA = bad
			} else {
				c.Cluster.Trust.KubernetesCA = bad
			}
			if VerifyWorker(c, r.Installer, raw) == nil {
				t.Fatal("wrong worker issuer accepted")
			}
			bound, err := WorkerRequest(c, f.keys["west"])
			must(t, err)
			defer clear(bound.NetworkPatch)
			bound.Secrets = s.Secrets
			if out, err := Generate(t.Context(), bound); err == nil || out != nil {
				t.Fatal("worker generated from different authority")
			}
		})
	}
}
