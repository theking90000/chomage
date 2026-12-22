package talosconfig

import (
	"bytes"
	"crypto/rand"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/infrastructure/bootstrap/versions"
	"github.com/theking90000/chomage/infrastructure/networking"
)

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

var (
	ip   = netip.MustParseAddr
	cidr = netip.MustParsePrefix
)

func synthetic(t *testing.T) Request {
	t.Helper()

	secret, err := NewSecrets(t.Context(), versions.Talos)
	must(t, err)
	t.Cleanup(func() { clear(secret) })
	return Request{
		Name: "synthetic", Hostname: "beacon", Role: "controlplane", NodeCount: 1,
		Endpoint: ip("192.0.2.10"), AdditionalSANs: []netip.Addr{ip("198.51.100.40")},
		TalosVersion: versions.Talos, KubernetesVersion: versions.Kubernetes, Disk: "/dev/vda",
		Installer: "factory.talos.dev/metal-installer/" + strings.Repeat("a", 64) + "@sha256:" + strings.Repeat("b", 64),
		Secrets:   secret, Link: "ens3", AdminIPv4: cidr("203.0.113.8/32"),
	}
}

func network(t *testing.T, r Request) (Request, Request) {
	t.Helper()
	m := networking.Mesh{
		Hub: "hub", Endpoint: netip.MustParseAddrPort("192.0.2.10:51820"),
		Members: networkplan.Topology{
			"10.68.0.1": {Address: "10.68.0.1", Machine: "hub", Endpoint: "192.0.2.10:51820"},
			"10.68.0.2": {Address: "10.68.0.2", Machine: "spoke"},
		},
		Nodes: map[string]networking.Node{
			"hub":   {Link: "ens3", ControlPlane: true, IPv4: cidr("192.0.2.10/32"), Gateway4: ip("192.0.2.1"), Tunnel: ip("10.68.0.1")},
			"spoke": {Link: "eth0", DHCP4: true, Tunnel: ip("10.68.0.2")},
		},
		AdminCIDRs: []netip.Prefix{r.AdminIPv4}, TransportCIDRs: []netip.Prefix{cidr("198.51.100.7/32")},
		PodCIDRs: []netip.Prefix{cidr(podSubnet)},
	}
	keys := map[string][]byte{}
	for name, n := range m.Nodes {
		key := make([]byte, 32)
		rand.Read(key)
		public, err := networking.PublicKey(key)
		must(t, err)
		n.PublicKey = public
		m.Nodes[name] = n
		keys[name] = key
	}
	r.Link = ""
	r.AdminIPv4 = netip.Prefix{}
	r.NodeCount = len(m.Nodes)
	r.Endpoint = m.Nodes["hub"].Tunnel
	r.MeshIP = r.Endpoint
	patch, err := m.Render("hub", keys["hub"])
	must(t, err)
	r.NetworkPatch = patch
	worker := r
	worker.Role = "worker"
	worker.MeshIP = m.Nodes["spoke"].Tunnel
	worker.Hostname = "spoke"
	worker.Disk = "/dev/nvme0n1"
	worker.NetworkPatch, err = m.Render("spoke", keys["spoke"])
	must(t, err)
	return r, worker
}

func TestGenerateMetal(t *testing.T) {
	r := synthetic(t)
	static := r
	static.IPv4 = cidr("192.0.2.10/32")
	static.Gateway4 = ip("192.0.2.254")
	static.Resolvers = []netip.Addr{ip("192.0.2.53")}
	onLink := static
	onLink.IPv4 = cidr("192.0.2.10/24")
	onLink.Disk = "/dev/sda"
	hub, worker := network(t, r)
	for _, tc := range []struct {
		name    string
		request Request
	}{
		{"single-dhcp", r}, {"single-static", static}, {"single-subnet", onLink}, {"mesh-controlplane", hub}, {"mesh-worker", worker},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := Generate(t.Context(), tc.request)
			must(t, err)
			defer clear(cfg)
			if !bytes.Contains(cfg, []byte(tc.request.Installer)) || !bytes.Contains(cfg, []byte(tc.request.Disk)) ||
				bytes.Contains(cfg, []byte("wipe: true")) {
				t.Fatal("unsafe installer configuration")
			}
			if tc.request.Role == "worker" {
				if bytes.Contains(cfg, []byte("PRIVATE KEY")) {
					t.Fatal("worker received a private signer")
				}
			} else if !bytes.Contains(cfg, []byte("384Mi")) || !bytes.Contains(cfg, []byte("128Mi")) || !bytes.Contains(cfg, []byte("48Mi")) {
				t.Fatal("missing control plane memory requests")
			} else if !bytes.Contains(cfg, []byte("NoSchedule")) {
				t.Fatal("control plane is schedulable")
			}
		})
	}
	t.Run("existing control plane", func(t *testing.T) {
		cfg, err := Generate(t.Context(), hub)
		must(t, err)
		defer clear(cfg)
		docs := documents(cfg)
		for _, doc := range docs {
			if controlPlaneRequests[documentID(doc)] != nil {
				delete(doc, "resources")
			}
		}
		old, err := encode(docs)
		must(t, err)
		defer clear(old)
		updated, err := WithControlPlaneRequests(old, hub.Hostname)
		must(t, err)
		defer clear(updated)
		got, err := ConfigDigest(updated)
		must(t, err)
		want, err := ConfigDigest(cfg)
		must(t, err)
		if got != want {
			t.Fatal("live update differs from fresh control plane")
		}
		custom := bytes.Replace(cfg, []byte("384Mi"), []byte("400Mi"), 1)
		defer clear(custom)
		if _, err := WithControlPlaneRequests(custom, hub.Hostname); err == nil {
			t.Fatal("overwrote custom requests")
		}
	})
	t.Run("bootstrap-client", func(t *testing.T) {
		_, b, kube, err := InitialClients(t.Context(), r)
		defer clear(kube)
		must(t, err)
		defer clear(b)
		var d client
		if !decodeOne(b, &d) || !slices.Equal(d.Contexts[r.Name].Endpoints, []string{r.Endpoint.String()}) {
			t.Fatal("missing explicit Talos endpoint")
		}
	})
}
