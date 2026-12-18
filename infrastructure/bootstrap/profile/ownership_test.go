package profile

import (
	"bytes"
	"maps"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
)

func TestCredentialOwners(t *testing.T) {
	f := newFixture(t)
	c, err := config(f.root)
	must(t, err)
	// A historical unbound instance can be read with its exact original
	// authority, but an arbitrary repository cannot claim it.
	legacy := map[string][]byte{"authority.json": authority(c)}
	if !owns(c, legacy) {
		t.Fatal("lost original authority")
	}
	copied := c
	remote := *c.GitOps
	remote.Repository = "ssh://git@github.com/synthetic/other.git"
	copied.GitOps = &remote
	if owns(copied, legacy) {
		t.Fatal("legacy authority accepted another repository")
	}
	raw := ownership(c, true)
	files := map[string][]byte{"authority.json": raw, "talosconfig": {1}, "kubeconfig": {2}}
	if !owns(c, files) || owns(copied, files) {
		t.Fatal("invalid credential ownership")
	}
	m := c.Machines["cp"]
	for _, value := range []string{"Trust", "SystemUID", "Pending", "Identity", "Firmware", m.Identity.MAC, m.Identity.UUID, m.Identity.Disk} {
		if bytes.Contains(raw, []byte(value)) {
			t.Fatal("live identity entered the new authority record")
		}
	}
	changed := c
	changed.Machines = maps.Clone(c.Machines)
	m.Identity = intent.Identity{}
	changed.Machines["cp"] = m
	if !owns(changed, files) {
		t.Fatal("endpoint depends on hardware observations")
	}
	m.Address = "192.0.2.11"
	changed.Machines["cp"] = m
	if owns(changed, files) {
		t.Fatal("accepted endpoint substitution")
	}
	pins, err := signerPins(map[string][]byte{"talos-secrets.yaml": f.secrets})
	must(t, err)
	if pins != (intent.Trust{TalosCA: f.tc.pin, KubernetesCA: f.kc.pin}) {
		t.Fatal("unexpected derived trust")
	}
}
