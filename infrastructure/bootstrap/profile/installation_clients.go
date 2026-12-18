package profile

import (
	"bytes"
	"crypto/x509"
	"net"
	"slices"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
	"go.yaml.in/yaml/v3"
)

// An installation uses the specific operator identities made by
// talosconfig.InitialClients. Check those constraints in addition to the
// dedicated-profile schema, embedded key pairs and chains in CheckProfilesAt.
func installationPair(c intent.Config, t, k *archivedClient, export *talosSecrets) (time.Time, bool) {
	talos, kube := t.leaf, k.leaf
	if talos.KeyUsage != x509.KeyUsageDigitalSignature || len(talos.Subject.Names) != 1 ||
		!slices.Equal(talos.Subject.Organization, []string{"os:admin"}) ||
		kube.Subject.CommonName != "admin" || !slices.Equal(kube.Subject.Organization, []string{"system:masters"}) ||
		bytes.Equal(talos.RawSubjectPublicKeyInfo, kube.RawSubjectPublicKeyInfo) {
		return time.Time{}, false
	}
	name := c.Cluster.Name
	hub := c.InstallTarget()
	if c.Tunnel != nil {
		hub = c.Tunnel.Hub
	}
	address := c.ClientAddress(hub)
	tc := field(field(t.doc.Content[0], "contexts"), name)
	kc := k.doc.Content[0]
	cluster := field(onlyItem(kc, "clusters"), "cluster")
	context := field(onlyItem(kc, "contexts"), "context")
	user := "admin@" + name
	if address == "" || !equalString(onlyItem(tc, "endpoints"), address) || field(tc, "nodes") != nil ||
		!equalString(field(tc, "ca"), export.Certs.OS.Crt) ||
		!equalString(field(kc, "current-context"), user) || !equalString(field(context, "user"), user) ||
		!equalString(field(context, "namespace"), "default") ||
		!equalString(field(cluster, "server"), "https://"+net.JoinHostPort(address, "6443")) ||
		!equalString(field(cluster, "certificate-authority-data"), export.Certs.K8s.Crt) {
		return time.Time{}, false
	}
	start, end := talos.NotBefore, talos.NotAfter
	for _, cert := range []*x509.Certificate{kube, t.ca.Leaf, k.ca.Leaf} {
		if cert.NotBefore.After(start) {
			start = cert.NotBefore
		}
		end = earlier(end, cert.NotAfter)
	}
	return start.Add(end.Sub(start) / 2), end.After(start)
}

func onlyItem(parent *yaml.Node, name string) *yaml.Node {
	n := field(parent, name)
	if n == nil || n.Kind != yaml.SequenceNode || len(n.Content) != 1 {
		return nil
	}
	return n.Content[0]
}

func equalString(n *yaml.Node, value string) bool {
	return n != nil && n.Kind == yaml.ScalarNode && n.Tag == "!!str" && n.Value == value
}
