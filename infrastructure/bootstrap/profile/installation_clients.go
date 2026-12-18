package profile

import (
	"bytes"
	"context"
	"crypto/x509"
	"net"
	"reflect"
	"slices"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/theking90000/chomage/configuration/intent"
)

// OpenInstallation unlocks a draft or an interrupted installation in memory.
// Consent covers using short-lived clients now and including them in the
// next independently approved installation checkpoint. No checkpoint is
// made here. A fresh draft has no platform clients and cannot renew any.
func OpenInstallation(ctx context.Context, root string, c intent.Config, authorize func(Reissued) bool) (*Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !c.NeedsInstallation() {
		return nil, errCheckpoint
	}
	ring, err := installationRing(root, c)
	if err != nil {
		return nil, err
	}
	box, files, err := openKeyring(root, c, "", false, ring)
	if err != nil {
		return nil, err
	}
	s := &Session{box: box, files: files, cluster: c.Cluster.Name, checkpoint: ring}
	if c.Cluster.Trust == (intent.Trust{}) {
		if files["talosconfig"] != nil || files["kubeconfig"] != nil || files["talos-secrets.yaml"] != nil {
			err = errCheckpoint
		}
	} else if !s.HasPublisher() || !s.installationMatches(c) {
		err = errCheckpoint
	} else {
		s.pending = map[string][]byte{}
		_, err = stageClients(ctx, c, files, s.pending, func(plan Reissued) bool {
			// A passphrase prompt or the review itself can outlive a Git
			// update. Recheck both the public inventory and sealed bytes.
			if _, e := s.currentRing(root, c); e != nil || authorize == nil || !authorize(plan) {
				return false
			}
			_, e := s.currentRing(root, c)
			return e == nil
		})
	}
	if stopped := ctx.Err(); stopped != nil {
		err = stopped
	} else if _, e := s.currentRing(root, c); e != nil {
		err = errCheckpoint
	}
	if err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func installationRing(root string, c intent.Config) (*intent.Keyring, error) {
	docs, err := intent.ReadFiles(root)
	if err != nil {
		return nil, err
	}
	current, err := docs.Draft()
	if err != nil || !reflect.DeepEqual(current, c) {
		return nil, errCheckpoint
	}
	ring, err := docs.Keyring(c.Cluster.Name)
	if err != nil || ring == nil {
		return nil, errCheckpoint
	}
	return ring, nil
}

func (s *Session) currentRing(root string, c intent.Config) (*intent.Keyring, error) {
	if s.checkpoint == nil {
		return readKeyring(root, c.Cluster.Name)
	}
	ring, err := installationRing(root, c)
	if err != nil || !reflect.DeepEqual(s.checkpoint, ring) {
		return nil, errCheckpoint
	}
	return ring, nil
}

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
	address := c.Machines[hub].Address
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
