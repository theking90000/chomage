package talosconfig

import (
	"bytes"
	"crypto/ed25519"
	"golang.org/x/crypto/ssh"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
)

func TestVerifySingle(t *testing.T) {
	r := synthetic(t)
	c, err := instance.Load("../../../tests/fixtures/offline/chomage.yaml")
	must(t, err)
	c.Cluster.Name = r.Name
	trust, tc, kc, err := InitialClients(t.Context(), r)
	must(t, err)
	clear(tc)
	clear(kc)
	trust.Pending = instance.Installing
	c.Cluster.Trust = trust
	c.GitOps = &coreapi.GitOps{Repository: "ssh://git@github.com/synthetic/example.git", Branch: "main"}
	m := c.Machines[r.Hostname]
	m.Hostname = r.Hostname
	key, _, err := ed25519.GenerateKey(nil)
	must(t, err)
	pub, err := ssh.NewPublicKey(key)
	must(t, err)
	m.Address = m.Provisioning.Address
	m.Provisioning = &coreapi.Provisioning{Address: m.Address, User: "debian", HostKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub))), Link: r.Link, AdminIPv4: r.AdminIPv4.String()}
	c.Machines[r.Hostname] = m
	s, err := InstallationRequest(c, nil)
	must(t, err)
	s.Secrets = r.Secrets
	raw, err := Generate(t.Context(), s)
	must(t, err)
	defer clear(raw)
	must(t, VerifySingle(c, s.Installer, raw))
	c.Cluster.Trust.Pending = instance.Installing
	must(t, VerifySingle(c, s.Installer, raw))
	for old, replacement := range map[string]string{
		s.Installer: r.Installer, s.Disk: "/dev/vdb", s.Hostname: "unrelated", "wipe: false": "wipe: true",
		s.AdminIPv4.String(): "0.0.0.0/0", "ingress: block": "ingress: accept", s.Endpoint.String(): "192.0.2.3",
		"clientIdentifier: mac": "clientIdentifier: duid", "kind: UnattendedInstallConfig": "kind: AnotherConfiguration",
	} {
		modified := bytes.Replace(raw, []byte(old), []byte(replacement), 1)
		if bytes.Equal(raw, modified) || VerifySingle(c, s.Installer, modified) == nil {
			t.Errorf("accepted changed %s", old)
		}
		clear(modified)
	}
	for name, edit := range map[string]func(*instance.Config){
		"Talos CA":      func(c *instance.Config) { c.Cluster.Trust.TalosCA = "sha256:" + strings.Repeat("a", 64) },
		"Kubernetes CA": func(c *instance.Config) { c.Cluster.Trust.KubernetesCA = "sha256:" + strings.Repeat("b", 64) },
		"wrong stage":   func(c *instance.Config) { c.Cluster.Trust.Pending = instance.StartingEtcd },
		"version":       func(c *instance.Config) { c.Cluster.Talos = "v1.13.4" },
		"missing node":  func(c *instance.Config) { c.Machines = nil },
	} {
		copy := c
		edit(&copy)
		if VerifySingle(copy, s.Installer, raw) == nil {
			t.Errorf("accepted changed %s", name)
		}
	}
	if VerifySingle(c, r.Installer, raw) == nil || VerifySingle(c, s.Installer, nil) == nil || VerifySingle(c, s.Installer, bytes.Repeat(raw, 2)) == nil {
		t.Fatal("accepted mismatched or duplicate configuration")
	}
}
