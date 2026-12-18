package profile

import (
	"bytes"
	"encoding/base64"
	"maps"
	"path/filepath"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/artifacts"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
)

// Continue from the password-only hub drill. Each stage is read back
// without the old session, any client files or a local age identity.
func recoverWorker(t *testing.T, bound intent.Config, s *Session, pass string) {
	ctx := t.Context()
	defer func() { s.Close() }()
	c := bound
	c.Machines = maps.Clone(bound.Machines)
	c.Machines["arm"] = intent.Machine{Role: "worker", Address: "192.168.10.11"}
	worker := bound.Machines["cp"]
	worker.Hostname, worker.Address, worker.Role = "arm", "192.168.10.11", "worker"
	worker.Arch, worker.Firmware = "arm64", "uefi"
	worker.Identity.UUID, worker.Identity.MAC = "59e927e5-2450-46c9-8682-07af5d6e0fd9", "02:00:00:00:00:11"
	p := *worker.Provisioning
	p.Port, p.AdminIPv4 = 22, "192.168.10.1/32"
	worker.Provisioning = &p
	const source = "203.0.113.201"
	if _, _, e := s.PrepareWorker(ctx, c, worker, worker.Address); e == nil || !s.matches(c) {
		t.Fatal("guessed public egress from LAN address or lost the prior authority")
	}
	other := worker
	other.Identity.UUID = bound.Machines["cp"].Identity.UUID
	if _, _, e := s.PrepareWorker(ctx, c, other, source); e == nil || !s.matches(c) {
		t.Fatal("replaced existing private key")
	}
	original := map[string][]byte{}
	defer wipe(original)
	for name, b := range s.files {
		if name != tunnelFile && name != "authority.json" {
			original[name] = bytes.Clone(b)
		}
	}
	hubKeys, err := tunnelKeys(c, s.files)
	must(t, err)
	defer wipe(hubKeys)
	next, ring, err := s.PrepareWorker(ctx, c, worker, source)
	must(t, err)
	if !c.Machines["arm"].NeedsDiscovery() || c.NodeAddress("arm") != "" {
		t.Fatal("mutated declaration")
	}
	c = next
	for _, stage := range []string{intent.Prepared, intent.Booting, intent.Installing, ""} {
		if c.Cluster.Trust.Pending != stage || c.Cluster.Trust.SystemUID != bound.Cluster.Trust.SystemUID || c.NodeAddress("arm") != "10.68.0.2" || c.Tunnel.Peers["arm"].Source != source || c.Tunnel.Peers["cp"] != bound.Tunnel.Peers["cp"] {
			t.Fatal("changed identity or network", stage)
		}
		files, e := intent.Split(c)
		must(t, e)
		must(t, files.Put("Keyring", fixtureName, "keys.yaml", ring))
		var stream bytes.Buffer
		for i, name := range files.Names() {
			if i > 0 {
				stream.WriteString("---\n")
			}
			stream.Write(files[name])
		}
		home := t.TempDir()
		dir := t.TempDir()
		store(t, filepath.Join(dir, "joined.yaml"), stream.Bytes())
		s.Close()
		t.Setenv("HOME", home)
		t.Setenv("XDG_CONFIG_HOME", home)
		t.Setenv("CHOMAGE_RECOVERY_IDENTITY", "")
		supplyPassword(t, pass)
		c, e = config(dir)
		must(t, e)
		s, e = Open(dir, c)
		must(t, e)
		must(t, s.Verify(dir, c))
		for k, b := range original {
			if !bytes.Equal(b, s.files[k]) {
				t.Fatal("worker enrollment changed authority", k)
			}
		}
		keys, e := tunnelKeys(c, s.files)
		must(t, e)
		defer wipe(keys)
		id := c.Machines["cp"].Identity.UUID
		if !bytes.Equal(keys[id], hubKeys[id]) || len(keys) != 3 || c.Tunnel.Operator == nil || bound.Tunnel.Operator == nil ||
			!bytes.Equal(keys[operatorSlot], hubKeys[operatorSlot]) || *c.Tunnel.Operator != *bound.Tunnel.Operator {
			t.Fatal("lost tunnel identity")
		}
		for _, key := range keys {
			if bytes.Contains(stream.Bytes(), []byte(base64.StdEncoding.EncodeToString(key))) {
				t.Fatal("private key visible in YAML")
			}
		}
		bad := c
		network := *c.Tunnel
		network.Peers = maps.Clone(c.Tunnel.Peers)
		peer := network.Peers["arm"]
		peer.Source = "203.0.113.202"
		network.Peers["arm"] = peer
		bad.Tunnel = &network
		if s.matches(bad) {
			t.Fatal("accepted an unapproved public egress")
		}
		if _, e := s.PeerChange(ctx, bad, "cp"); e == nil {
			t.Fatal("rendered a foreign change")
		}
		if _, e := s.PeerChange(ctx, c, "arm"); e == nil {
			t.Fatal("made an existing-member payload for the new guest")
		}
		change, e := s.PeerChange(ctx, c, "cp")
		if stage == intent.Prepared {
			must(t, e)
			if bytes.Contains(change.Payload, []byte(base64.StdEncoding.EncodeToString(keys[operatorSlot]))) {
				t.Fatal("operator private key reached the hub")
			}
			got, e := talosconfig.ConfigDigest(change.Payload)
			clear(change.Payload)
			if e != nil || got != change.Desired || got == change.Previous {
				t.Fatal("invalid authenticated change")
			}
		} else if e == nil {
			t.Fatal("released a hub payload outside network preparation")
		}
		if _, _, e = s.Advance(c, intent.StartingEtcd, ""); e == nil {
			t.Fatal("worker entered etcd bootstrap")
		}
		if _, _, e = s.Advance(c, "", worker.Identity.UUID); e == nil {
			t.Fatal("changed verified kube-system UID")
		}
		cfg, e := s.MachineConfig(ctx, c)
		if stage == intent.Booting {
			must(t, e)
			rel, e := artifacts.Select(c.Cluster.Talos, worker.Arch)
			must(t, e)
			must(t, talosconfig.VerifyWorker(c, rel.Installer, cfg))
			if bytes.Contains(cfg, []byte(base64.StdEncoding.EncodeToString(keys[id]))) ||
				bytes.Contains(cfg, []byte(base64.StdEncoding.EncodeToString(keys[operatorSlot]))) ||
				!bytes.Contains(cfg, []byte(base64.StdEncoding.EncodeToString(keys[worker.Identity.UUID]))) {
				t.Fatal("mixed private network identities")
			}
			clear(cfg)
			_, e = s.RenewBoot(c)
			must(t, e)
		} else if e == nil {
			t.Fatal("released credentials outside boot reservation")
		}
		if stage == "" {
			must(t, c.Validate())
			if c.Cluster.Trust != bound.Cluster.Trust || c.NeedsInstallation() {
				t.Fatal("cluster trust changed after join")
			}
			return
		}
		to, uid := map[string]string{intent.Prepared: intent.Booting, intent.Booting: intent.Installing}[stage], ""
		if stage == intent.Installing {
			uid = bound.Cluster.Trust.SystemUID
		}
		c, ring, err = s.Advance(c, to, uid)
		must(t, err)
	}
}
