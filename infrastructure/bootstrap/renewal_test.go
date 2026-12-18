package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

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
		for _, marker := range []string{c.Cluster.Trust.SystemUID, "clients · " + clients + "\n", "2030-01-01T00:00:00Z", "Keyring stays unchanged", "24 hours"} {
			if !strings.Contains(out.String(), marker) {
				t.Fatal("missing disclosure", marker)
			}
		}
	}
}
