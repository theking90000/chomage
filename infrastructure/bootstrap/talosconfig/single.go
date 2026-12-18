package talosconfig

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/netip"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/artifacts"
)

// SingleRequest resolves a pinned, independently enrolled control plane. The
// caller supplies Secrets only after the public target passes all checks.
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
	if !r.validTarget() {
		return Request{}, errRequest
	}
	return r, nil
}

// VerifySingle rechecks the installation target at the transport boundary.
// It accepts only fresh Generate output. It does not import arbitrary Talos
// configuration or replace Generate's signer and native schema checks.
func VerifySingle(c intent.Config, installer string, raw []byte) error {
	r, err := SingleRequest(c)
	if err != nil || installer != r.Installer || len(raw) == 0 || len(raw) > limit ||
		(c.Cluster.Trust.Pending != intent.Booting && c.Cluster.Trust.Pending != intent.Installing) {
		return errRequest
	}
	docs := targetDocuments(raw, r)
	if docs == nil || !stringsMatch(list(docs["KubeAPIServerConfig"], "certExtraSANs"), r.sans()) ||
		text(docs["KubeNodeConfig"], "taints", "node-role.kubernetes.io/control-plane") != "NoSchedule" ||
		text(docs["KubeFlannelCNIConfig"], "backendType") != "host-gw" {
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
