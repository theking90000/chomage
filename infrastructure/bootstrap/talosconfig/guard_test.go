package talosconfig

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/netip"
	"strings"
	"testing"
)

const marker = "synthetic-private-marker"

func request() Request {
	return Request{Name: "synthetic", Hostname: "beacon", Role: "controlplane", NodeCount: 1,
		Endpoint: ip("192.0.2.10"), TalosVersion: Version, KubernetesVersion: "v1.37.1", Disk: "/dev/vda",
		Installer: "ghcr.io/siderolabs/installer@sha256:" + strings.Repeat("b", 64),
		Secrets:   []byte(marker), Link: "ens3", AdminIPv4: cidr("203.0.113.8/32")}
}

func TestRefuseUnboundRequest(t *testing.T) {
	for name, mutate := range map[string]func(*Request){
		"missing count":               func(r *Request) { r.NodeCount = 0 },
		"worker only":                 func(r *Request) { r.Role = "worker" },
		"unknown role":                func(r *Request) { r.Role = "service" },
		"partition":                   func(r *Request) { r.Disk = "/dev/vda1" },
		"nvme partition":              func(r *Request) { r.Disk = "/dev/nvme0n1p2" },
		"wildcard":                    func(r *Request) { r.Disk = "/dev/sd*" },
		"selector injection":          func(r *Request) { r.Disk = "/dev/vda\" || true || \"" },
		"unpinned image":              func(r *Request) { r.Installer = "ghcr.io/siderolabs/installer:v1.14.8" },
		"registry credentials":        func(r *Request) { r.Installer = "login:" + marker + "@" + r.Installer },
		"wrong version":               func(r *Request) { r.TalosVersion = "v1.14.7" },
		"floating Kubernetes":         func(r *Request) { r.KubernetesVersion = "latest" },
		"unsafe hostname":             func(r *Request) { r.Hostname = "unsafe\n---\n" + marker },
		"local endpoint":              func(r *Request) { r.Endpoint = ip("127.0.0.1") },
		"pod endpoint":                func(r *Request) { r.Endpoint = ip("10.244.0.8") },
		"service endpoint":            func(r *Request) { r.Endpoint = ip("10.96.0.1") },
		"invalid SAN":                 func(r *Request) { r.AdditionalSANs = []netip.Addr{ip("0.0.0.0")} },
		"missing admin":               func(r *Request) { r.AdminIPv4 = netip.Prefix{} },
		"admin subnet":                func(r *Request) { r.AdminIPv4 = cidr("192.0.2.0/24") },
		"admin pod":                   func(r *Request) { r.AdminIPv4 = cidr("10.244.0.3/32") },
		"invalid link":                func(r *Request) { r.Link = "lo" },
		"orphan gateway":              func(r *Request) { r.Gateway4 = ip("192.0.2.1") },
		"missing gateway":             func(r *Request) { r.IPv4 = cidr("192.0.2.10/32") },
		"subnet broadcast":            func(r *Request) { r.IPv4 = cidr("192.0.2.255/24"); r.Gateway4 = ip("192.0.2.1") },
		"missing tunnel":              func(r *Request) { r.NodeCount = 2 },
		"arbitrary single node patch": func(r *Request) { r.NetworkPatch = []byte("machine: {}") },
	} {
		t.Run(name, func(t *testing.T) {
			r := request()
			mutate(&r)
			data, err := Generate(t.Context(), r)
			if data != nil || !errors.Is(err, errRequest) {
				t.Fatal("unsafe request reached secret processing")
			}
		})
	}
}

func TestNetworkPatchIsNotAnInstallerPatch(t *testing.T) {
	base, worker := network(t, request())
	if _, _, err := patches(base); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Request){
		"wrong node count":                func(r *Request) { r.NodeCount++ },
		"wrong mesh owner":                func(r *Request) { r.MeshIP = ip("10.68.0.19") },
		"worker serving as control plane": func(r *Request) { *r = worker; r.Role = "controlplane" },
		"control plane serving as worker": func(r *Request) { r.Role = "worker" },
		"installer": func(r *Request) {
			r.NetworkPatch = append(bytes.Clone(r.NetworkPatch), []byte("---\napiVersion: v1alpha1\nkind: UnattendedInstallConfig\nprovisioning:\n  wipe: true\n")...)
		},
		"role override": func(r *Request) {
			r.NetworkPatch = append(bytes.Clone(r.NetworkPatch), []byte("---\nmachine:\n  type: worker\n")...)
		},
		"duplicate document": func(r *Request) { r.NetworkPatch = bytes.Repeat(r.NetworkPatch, 2) },
		"malformed":          func(r *Request) { r.NetworkPatch = []byte(marker) },
		"alias": func(r *Request) {
			r.NetworkPatch = bytes.Replace(r.NetworkPatch, []byte("name: wg0"), []byte("name: &bad wg0"), 1)
		},
		"default accept": func(r *Request) {
			r.NetworkPatch = bytes.Replace(r.NetworkPatch, []byte("ingress: block"), []byte("ingress: accept"), 1)
		},
		"wide admin": func(r *Request) {
			r.NetworkPatch = bytes.Replace(r.NetworkPatch, []byte("203.0.113.8/32"), []byte("0.0.0.0/0"), 1)
		},
		"broad public management": func(r *Request) {
			r.NetworkPatch = bytes.Replace(r.NetworkPatch, []byte("203.0.113.8/32"), []byte("203.0.113.0/24"), 1)
		},
		"unexpected envelope": func(r *Request) {
			r.NetworkPatch = bytes.Replace(r.NetworkPatch, []byte("publicKey:"), []byte("other:"), 1)
		},
		"default tunnel route": func(r *Request) {
			r.NetworkPatch = bytes.Replace(r.NetworkPatch, []byte("destination: 10.68.0.2/32"), []byte("destination: 0.0.0.0/0"), 1)
		},
		"wrong pod range": func(r *Request) {
			r.NetworkPatch = bytes.Replace(r.NetworkPatch, []byte(podSubnet), []byte("10.80.0.0/16"), 1)
		},
		"mismatched service": func(r *Request) { r.NetworkPatch = bytes.Replace(r.NetworkPatch, []byte("50000"), []byte("50009"), 1) },
		"extra role": func(r *Request) {
			r.NetworkPatch = bytes.Replace(r.NetworkPatch, []byte("chomage-trustd"), []byte("other-rule"), 1)
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := base
			change(&r)
			a, b, err := patches(r)
			if a != nil || b != nil || !errors.Is(err, errNetwork) {
				t.Fatal("unauthorized or mismatched patch was accepted")
			}
		})
	}
}

func TestSecretAndProcessBoundaries(t *testing.T) {
	r := request()
	if out, err := Generate(t.Context(), r); out != nil || !errors.Is(err, errInput) || strings.Contains(err.Error(), marker) {
		t.Fatal("invalid secrets accepted or reflected in error")
	}
	r.Role = "worker"
	if out, err := TalosClient(t.Context(), r); out != nil || !errors.Is(err, errRequest) {
		t.Fatal("worker requested admin client")
	}
	if out, err := NewSecrets(t.Context(), "v1.14.7"); out != nil || !errors.Is(err, errTool) {
		t.Fatal("accepted wrong Talos version")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if out, err := Generate(ctx, r); out != nil || !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancelled generation")
	}
	fd, err := input([]byte(marker))
	must(t, err)
	defer fd.Close()
	if _, err := fd.Write([]byte("changed")); err == nil {
		t.Fatal("credential descriptor remained writable")
	}
	b, err := io.ReadAll(fd)
	must(t, err)
	if string(b) != marker {
		t.Fatal("unexpected descriptor contents")
	}
	var out bounded
	if _, err := out.Write(make([]byte, limit+1)); err == nil || out.Len() != 0 {
		t.Fatal("unbounded output accepted")
	}
}
