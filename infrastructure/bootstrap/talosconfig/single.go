package talosconfig

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/netip"
	"slices"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/artifacts"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/versions"
	"github.com/theking90000/chomage/infrastructure/networking"
)

// TunnelMesh reconstructs only the members with authenticated assignments.
// Validate the full inventory first so a suspended or malformed assignment
// cannot be hidden by projecting the currently enrolled machines.
func TunnelMesh(c instance.Config) (networking.Mesh, error) {
	if c.Tunnel == nil || c.ValidateCredentials() != nil {
		return networking.Mesh{}, errRequest
	}
	c = c.Enrolled()
	t := c.Tunnel
	mesh := networking.Mesh{
		Members: t.Members, Hub: t.Hub, Endpoint: netip.MustParseAddrPort(t.Endpoint), DefaultEndpoint: t.DefaultEndpoint,
		Nodes:    make(map[string]networking.Node, len(c.Machines)),
		AdminAPI: true, PodCIDRs: []netip.Prefix{pods},
	}
	mesh.External = t.External
	operator := *t.Operator
	mesh.Operator = &operator
	mesh.AdminCIDRs = []netip.Prefix{netip.MustParsePrefix(operator.Address + "/32")}
	for name, m := range c.Machines {
		p := m.Provisioning
		if m.Hostname == "" || m.Uplink() == "" || m.Uplink() == "siderolinktun" ||
			p != nil && p.AdminIPv4 == m.Address+"/32" {
			return networking.Mesh{}, errRequest
		}
		peer := t.Peers[name]
		node := networking.Node{
			Link: m.Uplink(), MAC: m.Identity.MAC, DHCP4: m.ObservedIPv4 == nil, Tunnel: netip.MustParseAddr(peer.Address),
			PublicKey: peer.PublicKey, ControlPlane: m.Role == "controlplane",
		}
		if ip := m.ObservedIPv4; ip != nil {
			if !ip.Prefix.Addr().Is4() || ip.Prefix.Addr().String() != m.Address || len(ip.Resolvers) == 0 ||
				t.Overlaps(ip.Prefix) || t.Overlaps(netip.PrefixFrom(ip.Gateway, 32)) {
				return networking.Mesh{}, errNetwork
			}
			for _, resolver := range ip.Resolvers {
				if !resolver.Is4() || resolver == ip.Prefix.Addr() || t.Overlaps(netip.PrefixFrom(resolver, 32)) {
					return networking.Mesh{}, errNetwork
				}
			}
			node.IPv4, node.Gateway4, node.Resolvers = ip.Prefix, ip.Gateway, ip.Resolvers
		}
		mesh.Nodes[name] = node
	}
	if err := mesh.Validate(); err != nil {
		return networking.Mesh{}, err
	}
	return mesh, nil
}

func installationTarget(c instance.Config, role string) (Request, networking.Mesh, error) {
	var mesh networking.Mesh
	trust := c.Cluster.Trust
	if trust.Pending == "" {
		return Request{}, mesh, errRequest
	}
	if c.Tunnel != nil {
		var err error
		mesh, err = TunnelMesh(c)
		if err != nil {
			return Request{}, mesh, err
		}
	} else if c.ValidateCredentials() != nil {
		return Request{}, mesh, errRequest
	}
	c = c.Enrolled()
	name := c.InstallTarget()
	m := c.Machines[name]
	if m.Role != role {
		return Request{}, mesh, errRequest
	}
	if trust.Joining == "" {
		if role != "controlplane" || len(c.Machines) != 1 || trust.SystemUID != "" {
			return Request{}, mesh, errRequest
		}
	} else {
		if c.Tunnel == nil || !coreapi.UUID(trust.SystemUID) || trust.Joining != name || name == mesh.Hub ||
			!slices.Contains([]string{instance.Prepared, instance.Installing}, trust.Pending) {
			return Request{}, mesh, errRequest
		}
	}
	r, err := enrolledRequest(c, name, mesh)
	return r, mesh, err
}

// enrolledRequest takes a validated projection, never the waiting inventory.
// The installation and peer-change gates authorize their targets separately.
func enrolledRequest(c instance.Config, name string, mesh networking.Mesh) (Request, error) {
	if err := versions.Check(c.Cluster); err != nil {
		return Request{}, err
	}
	m := c.Machines[name]
	release, err := artifacts.Select(c.Cluster.Talos, m.Arch)
	if err != nil || !coreapi.SupportedFirmware(m.Arch, m.Firmware) ||
		m.Provisioning == nil && mesh.Operator == nil || m.Provisioning != nil && m.Address+"/32" == m.Provisioning.AdminIPv4 {
		return Request{}, errRequest
	}
	r := Request{
		Name: c.Cluster.Name, Role: m.Role, Hostname: m.Hostname, Disk: m.Identity.Disk, Installer: release.Installer,
		TalosVersion: c.Cluster.Talos, KubernetesVersion: c.Cluster.Kubernetes,
		NodeCount: len(c.Machines),
	}
	if m.Role == "worker" {
		r.workerTrust = c.Cluster.Trust
	} else if mesh.Operator == nil {
		var err error
		r.AdminIPv4, err = netip.ParsePrefix(m.Provisioning.AdminIPv4)
		if err != nil {
			return Request{}, errRequest
		}
	}
	if c.Tunnel != nil {
		if c.Tunnel.RecoveryEndpoint(name) {
			r.AdminIPv4 = mesh.AdminCIDRs[0]
			r.operatorKey = mesh.Operator.PublicKey
		}
		r.MeshIP = mesh.Nodes[name].Tunnel
		r.Endpoint = mesh.Nodes[mesh.Hub].Tunnel
		r.apiHosts = apiRecords(c.Tunnel)
		if m.Role == "controlplane" && len(c.ControlPlanes()) > 1 {
			r.serviceAccountIssuer = c.Cluster.Trust.ServiceAccountIssuer
			if r.serviceAccountIssuer == "" {
				return Request{}, errRequest
			}
		}
		return r, nil
	}
	r.Endpoint, err = netip.ParseAddr(m.Address)
	if err != nil || m.Provisioning == nil {
		return Request{}, errRequest
	}
	r.Link, r.uplinkMAC = m.Provisioning.Link, m.Identity.MAC
	if !r.validTarget() {
		return Request{}, errRequest
	}
	return r, nil
}

// InstallationRequest binds an initial or joining control plane to its own key.
// The caller supplies Secrets, then clears the returned NetworkPatch.
func InstallationRequest(c instance.Config, private []byte) (Request, error) {
	return installationRequest(c, "controlplane", private)
}

// WorkerRequest binds the single pending worker to its own private tunnel
// key and the existing hub. The caller supplies the authenticated cluster
// export in Secrets for generation and clears NetworkPatch after use.
func WorkerRequest(c instance.Config, private []byte) (Request, error) {
	return installationRequest(c, "worker", private)
}

func installationRequest(c instance.Config, role string, private []byte) (Request, error) {
	r, mesh, err := installationTarget(c, role)
	if err != nil {
		return Request{}, err
	}
	return r.withNetwork(mesh, c.InstallTarget(), private)
}

func (r Request) withNetwork(mesh networking.Mesh, name string, private []byte) (Request, error) {
	if r.MeshIP.IsValid() {
		var err error
		r.uplinkMAC = mesh.Nodes[name].MAC
		r.NetworkPatch, err = mesh.Render(name, private)
		if err != nil {
			return Request{}, err
		}
		r.meshHash = sha256.Sum256(r.NetworkPatch)
		for id, n := range mesh.Nodes {
			if id != name {
				peer := n.Tunnel.String() + "/32"
				r.nodeIPs = append(r.nodeIPs, peer)
				if n.ControlPlane {
					r.controlIPs = append(r.controlIPs, peer)
				}
			}
		}
		plan, err := mesh.WireGuard(name)
		if err != nil {
			clear(r.NetworkPatch)
			return Request{}, err
		}
		r.wireIngress = wireRule(plan)
	} else if len(private) != 0 {
		return Request{}, errNetwork
	}
	if !r.validTarget() {
		clear(r.NetworkPatch)
		return Request{}, errRequest
	}
	return r, nil
}

// VerifySingle rechecks one control plane target at the transport boundary.
// It accepts only fresh Generate output. It does not import arbitrary Talos
// configuration or replace Generate's signer and native schema checks.
func VerifySingle(c instance.Config, installer string, raw []byte) error {
	return verifyInstallation(c, installer, raw, "controlplane")
}

// VerifyWorker checks the generated payload against a bound worker
// target. The caller must separately authenticate the Key resources because
// the public inventory contains no copy or digest of the join tokens.
func VerifyWorker(c instance.Config, installer string, raw []byte) error {
	return verifyInstallation(c, installer, raw, "worker")
}

func verifyInstallation(c instance.Config, installer string, raw []byte, role string) error {
	if len(raw) == 0 || len(raw) > limit ||
		c.Cluster.Trust.Pending != instance.Installing {
		return errRequest
	}
	// Rebuild the expected patch from the public inventory. Only the private
	// scalar is taken from the payload, and Render verifies its public half.
	var private []byte
	extra := map[string][]byte{}
	if c.Tunnel != nil {
		for _, doc := range documents(raw) {
			if text(doc, "kind") != "WireguardConfig" {
				continue
			}
			b, err := base64.StdEncoding.Strict().DecodeString(text(doc, "privateKey"))
			defer clear(b)
			if err != nil || len(b) != 32 {
				return errVerify
			}
			if text(doc, "name") == "wg0" {
				if private != nil {
					return errVerify
				}
				private = b
			} else {
				for _, t := range c.Additional {
					if t.LinkName() == text(doc, "name") {
						extra[t.Members[t.Peers[c.InstallTarget()].Address].Key] = b
					}
				}
			}
		}
	}
	r, err := installationRequest(c, role, private)
	defer clear(r.NetworkPatch)
	if err != nil || installer != r.Installer {
		return errRequest
	}
	if err := r.AttachNetworks(c, c.InstallTarget(), extra); err != nil {
		return err
	}
	docs := targetDocuments(raw, r)
	if role == "worker" {
		if docs == nil || !verifyWorkerDocuments(docs, r, c.Cluster.Trust) {
			return errVerify
		}
		return nil
	}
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
