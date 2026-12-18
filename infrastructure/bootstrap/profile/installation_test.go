package profile

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"maps"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
)

func TestRecoverEachInstallationPhase(t *testing.T) {
	if testing.Short() {
		t.Skip("full-cost passphrase derivations")
	}
	if _, err := exec.LookPath("talosctl"); err != nil {
		t.Skip("requires local talosctl")
	}
	f := newFixture(t)
	root := t.TempDir()
	c, err := config(f.root)
	must(t, err)
	m := c.Machines["cp"]
	host, _, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	pub, err := ssh.NewPublicKey(host)
	must(t, err)
	m.Hostname, m.Firmware = "cp", "bios"
	m.Provisioning = &intent.Provisioning{User: "debian", HostKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub))), Link: "ens3", AdminIPv4: "198.51.100.40/32"}
	c.Machines["cp"] = m
	pass := rand.Text()
	supplyPassword(t, pass)
	s, initial, err := New(t.Context(), root, c, "passphrase", InitialKeys{Dashboard: true, Publisher: true})
	must(t, err)
	defer func() { s.Close() }()
	stale := capture(t, f.profile)
	draft := c
	c, ring, err := s.Prepare(t.Context(), c)
	must(t, err)
	if _, _, err = s.Prepare(t.Context(), draft); err == nil {
		t.Fatal("generated a second authority")
	}
	reference := map[string][]byte{}
	defer wipe(reference)
	for k, b := range s.files {
		if k != "authority.json" {
			reference[k] = bytes.Clone(b)
		}
	}
	for _, stage := range []string{intent.Prepared, intent.Booting, intent.Installing, intent.StartingEtcd, ""} {
		if c.Cluster.Trust.Pending != stage || !maps.Equal(ring.PublicKeys, initial.PublicKeys) {
			t.Fatal("bad transition")
		}
		renewed, renewalErr := s.RenewBoot(c)
		if stage == intent.Booting {
			must(t, renewalErr)
			if renewed.Encrypted == ring.Encrypted || !maps.Equal(renewed.PublicKeys, ring.PublicKeys) ||
				renewed.SOPSRecipient != ring.SOPSRecipient {
				t.Fatal("renewal must change only the ciphertext")
			}
			ring = renewed // Recover the renewed checkpoint on a clean workstation.
		} else if renewalErr == nil {
			t.Fatal("renewed a reservation outside the boot stage")
		}
		files, err := intent.Split(c)
		must(t, err)
		must(t, files.Put("Keyring", fixtureName, "arbitrary.yaml", ring))
		dir := t.TempDir()
		var stream bytes.Buffer
		for i, name := range files.Names() {
			if i > 0 {
				stream.WriteString("---\n")
			}
			stream.Write(files[name])
		}
		for name, b := range reference {
			if len(b) > 0 && !strings.HasSuffix(name, ".pub") && bytes.Contains(stream.Bytes(), b) {
				t.Fatal("leaked credential", name)
			}
		}
		store(t, filepath.Join(dir, "all.yaml"), stream.Bytes())
		s.Close()
		f.cleanHome(t)
		c, err = config(dir)
		must(t, err)
		supplyPassword(t, pass)
		s, err = Open(dir, c)
		must(t, err)
		for name, b := range reference {
			if !bytes.Equal(b, s.files[name]) {
				t.Fatal("lost credential", name)
			}
		}
		if stage == "" {
			must(t, c.Validate())
			if _, _, err = s.Advance(c, intent.Booting, ""); err == nil {
				t.Fatal("reentered installation after completion")
			}
			break
		}
		if c.Validate() == nil {
			t.Fatal("checkpoint authorized ordinary reconciliation")
		}
		changed := c
		changed.Machines = maps.Clone(c.Machines)
		other := m
		other.Identity.Disk = "/dev/vdb"
		changed.Machines["cp"] = other
		next := map[string]string{intent.Prepared: intent.Booting, intent.Booting: intent.Installing, intent.Installing: intent.StartingEtcd}[stage]
		uid := ""
		if stage == intent.StartingEtcd {
			uid = "9ccf66eb-8197-495a-8a46-41edefb7b17e"
		}
		if _, _, err = s.Advance(changed, next, uid); err == nil {
			t.Fatal("retargeted installation")
		}
		if _, err = s.RenewBoot(changed); err == nil {
			t.Fatal("retargeted boot reservation")
		}
		if _, _, err = s.Advance(c, stage, uid); err == nil {
			t.Fatal("repeated transition")
		}
		if _, _, err = s.Advance(c, "", ""); err == nil {
			t.Fatal("skipped trust checks")
		}
		data, e := s.MachineConfig(t.Context(), c)
		if stage == intent.Booting {
			must(t, e)
			r, err := talosconfig.SingleRequest(c)
			must(t, err)
			must(t, talosconfig.VerifySingle(c, r.Installer, data))
		} else if e == nil || data != nil {
			t.Fatal("machine configuration released outside the boot stage")
		}
		clear(data)
		c, ring, err = s.Advance(c, next, uid)
		must(t, err)
	}
	assertSame(t, stale, f.profile)
}
