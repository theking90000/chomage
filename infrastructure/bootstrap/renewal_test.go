package main

import (
	"bytes"
	"crypto/ed25519"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
)

func TestRenewalConsent(t *testing.T) {
	c, err := intent.Load("../../examples/chomage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if renewalApproval(c, true) != nil || renewalApproval(c, false) == nil {
		t.Fatal("only a regular run may request renewal")
	}
	cert := profile.Reissued{Talos: true, Expires: time.Unix(1893456000, 0)}
	for _, response := range []string{"", "\n", "yes\n", c.Cluster.Name + "\n", "renew someone\n", "renew " + c.Cluster.Name, strings.Repeat(" ", 130) + "renew " + c.Cluster.Name + "\n"} {
		var out bytes.Buffer
		if askRenewal(strings.NewReader(response), &out, c, cert) {
			t.Fatal("incomplete or unrelated consent accepted")
		}
	}
	for _, clients := range []string{"Talos", "Kubernetes", "Talos, Kubernetes"} {
		cert.Talos = strings.Contains(clients, "Talos")
		cert.Kubernetes = strings.Contains(clients, "Kubernetes")
		var out bytes.Buffer
		if !askRenewal(strings.NewReader("renew "+c.Cluster.Name+"\n"), &out, c, cert) {
			t.Fatal("complete consent rejected")
		}
		for _, marker := range []string{c.Cluster.Trust.SystemUID, "clients · " + clients + "\n", "2030-01-01T00:00:00Z", "Key resources stay unchanged", "24 hours"} {
			if !strings.Contains(out.String(), marker) {
				t.Fatal("missing disclosure", marker)
			}
		}
	}
}

func TestInstallationRenewalConsent(t *testing.T) {
	c, err := intent.Load("../../examples/chomage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	c.GitOps = &intent.GitOps{Repository: "ssh://git@example.test/team/lab.git", Branch: "main", SyncNamespace: intent.DefaultSync, WorkloadNamespace: intent.DefaultWorkloads}
	pub, err := ssh.NewPublicKey(ed25519.NewKeyFromSeed(bytes.Repeat([]byte{1}, ed25519.SeedSize)).Public())
	if err != nil {
		t.Fatal(err)
	}
	m := c.Machines["beacon"]
	m.Hostname = "beacon"
	m.Provisioning = &intent.Provisioning{User: "debian", Port: 22, HostKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub))), Link: "ens3", AdminIPv4: "198.51.100.40/32"}
	c.Machines["beacon"] = m
	c.Cluster.Trust.SystemUID = ""
	c.Cluster.Trust.Pending = intent.Installing
	cert := profile.Reissued{Talos: true, Kubernetes: true, Expires: time.Unix(1893456000, 0)}
	var out bytes.Buffer
	approve := func() bool { return askRenewal(strings.NewReader("renew "+c.Cluster.Name+"\n"), &out, c, cert) }
	if !approve() {
		t.Fatal("cannot recover an unbound installation", c.ValidateCredentials())
	}
	for _, marker := range []string{"initial binding pending", "Installing beacon", c.Cluster.Trust.TalosCA, c.Cluster.Trust.KubernetesCA, "encrypted Key resources", "separately approved installation checkpoint", "no permission to change Git or the platform"} {
		if !strings.Contains(out.String(), marker) {
			t.Fatal("missing disclosure", marker)
		}
	}
	if strings.Contains(out.String(), "Key resources stay unchanged") {
		t.Fatal("undisclosed persistence")
	}
	c.Cluster.Trust = intent.Trust{}
	out.Reset()
	if approve() || out.Len() > 0 {
		t.Fatal("renewal without pinned authority")
	}
}
