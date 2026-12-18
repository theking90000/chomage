package talosconfig

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/netip"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/artifacts"
	"github.com/theking90000/chomage/infrastructure/networking"
)

// SingleRequest resolves only the public target, including the node's
// private network address when a Tunnel is present. Generation requires
// InstallationRequest to also attach the authenticated private network patch.
func SingleRequest(c intent.Config) (Request, error) {
	if c.Cluster.Trust.Pending == "" || c.ValidateCredentials() != nil || len(c.Machines) != 1 {
		return Request{}, errRequest
	}
	m := c.Machines[c.Names()[0]]
	release, err := artifacts.Select(c.Cluster.Talos, m.Arch)
	if err != nil || c.Cluster.Kubernetes != "v1.37.1" || c.Cluster.Flux != "v2.10.2" || m.Arch == "amd64" && m.Firmware != "bios" ||
		m.Provisioning == nil || m.Address+"/32" == m.Provisioning.AdminIPv4 {
		return Request{}, errRequest
	}
	r := Request{
		Name: c.Cluster.Name, Role: m.Role, Hostname: m.Hostname, Disk: m.Identity.Disk, Installer: release.Installer,
		TalosVersion: c.Cluster.Talos, KubernetesVersion: c.Cluster.Kubernetes,
		Endpoint: netip.MustParseAddr(m.Address), NodeCount: 1,
		Link: m.Provisioning.Link, AdminIPv4: netip.MustParsePrefix(m.Provisioning.AdminIPv4),
	}
	if t := c.Tunnel; t != nil {
		if err := hubNetwork(c).Validate(); err != nil {
			return Request{}, err
		}
		r.AdditionalSANs = []netip.Addr{r.Endpoint}
		r.MeshIP = netip.MustParseAddr(c.NodeAddress(t.Hub))
		r.Endpoint = r.MeshIP
		r.Link = ""
		return r, nil
	}
	if !r.validTarget() {
		return Request{}, errRequest
	}
	return r, nil
}

// hubNetwork is reached only after validation of the initial control plane.
// Operator clients connect to Machine.address. Kubernetes and etcd use the
// assigned address on wg0. The UDP endpoint identifies a separate transport.
func hubNetwork(c intent.Config) networking.Mesh {
	t := c.Tunnel
	peer := t.Peers[t.Hub]
	p := c.Machines[t.Hub].Provisioning
	return networking.Mesh{
		Hub:      t.Hub,
		Endpoint: netip.MustParseAddrPort(t.Endpoint),
		Nodes: map[string]networking.Node{
			t.Hub: {Link: p.Link, DHCP4: true, Tunnel: netip.MustParseAddr(peer.Address), PublicKey: peer.PublicKey, ControlPlane: true},
		},
		AdminCIDRs: []netip.Prefix{netip.MustParsePrefix(p.AdminIPv4)},
		AdminAPI:   true,
		PodCIDRs:   []netip.Prefix{pods},
	}
}

// InstallationRequest binds a private key to the enrolled public identity.
// The caller supplies Secrets, then clears the returned NetworkPatch.
func InstallationRequest(c intent.Config, private []byte) (Request, error) {
	r, err := SingleRequest(c)
	if err != nil {
		return Request{}, err
	}
	if t := c.Tunnel; t != nil {
		r.NetworkPatch, err = hubNetwork(c).Render(t.Hub, private)
		if err != nil {
			return Request{}, err
		}
	} else if len(private) != 0 {
		return Request{}, errNetwork
	}
	if !r.validTarget() {
		clear(r.NetworkPatch)
		return Request{}, errRequest
	}
	return r, nil
}

// VerifySingle rechecks the installation target at the transport boundary.
// It accepts only fresh Generate output. It does not import arbitrary Talos
// configuration or replace Generate's signer and native schema checks.
func VerifySingle(c intent.Config, installer string, raw []byte) error {
	if len(raw) == 0 || len(raw) > limit ||
		(c.Cluster.Trust.Pending != intent.Booting && c.Cluster.Trust.Pending != intent.Installing) {
		return errRequest
	}
	// Rebuild the expected patch from the public inventory. Only the private
	// scalar is taken from the payload, and Render verifies its public half.
	var private []byte
	if c.Tunnel != nil {
		for _, doc := range documents(raw) {
			if text(doc, "kind") != "WireguardConfig" {
				continue
			}
			if private != nil {
				return errVerify
			}
			b, err := base64.StdEncoding.Strict().DecodeString(text(doc, "privateKey"))
			defer clear(b)
			if err != nil || len(b) != 32 {
				return errVerify
			}
			private = b
		}
	}
	r, err := InstallationRequest(c, private)
	defer clear(r.NetworkPatch)
	if err != nil || installer != r.Installer {
		return errRequest
	}
	docs := targetDocuments(raw, r)
	if docs == nil || !verifyControlPlaneNetwork(docs, r) {
		return errVerify
	}
	// The root Talos document uses base64. The Kubernetes signer is PEM
	// encoded directly in a separate v1alpha1 document.
	os := ca{Crt: text(docs[""], "machine", "ca", "crt"), Key: text(docs[""], "machine", "ca", "key")}
	issuer := docs["KubeAPIServerCAConfig"]
	encoded := func(field string) string {
		return base64.StdEncoding.EncodeToString([]byte(text(issuer, "issuingCA", field)))
	}
	kube := ca{Crt: encoded("cert"), Key: encoded("key")}
	for pin, signer := range map[string]ca{c.Cluster.Trust.TalosCA: os, c.Cluster.Trust.KubernetesCA: kube} {
		cert := signer.pair()
		if cert == nil || !cert.IsCA || fmt.Sprintf("sha256:%x", sha256.Sum256(cert.Raw)) != pin {
			return errVerify
		}
	}
	return nil
}
