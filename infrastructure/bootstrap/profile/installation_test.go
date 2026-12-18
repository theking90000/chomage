package profile

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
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
	t.Run("direct", func(t *testing.T) { recoverInstallation(t, false) })
	t.Run("tunnel", func(t *testing.T) { recoverInstallation(t, true) })
}

func recoverInstallation(t *testing.T, tunnel bool) {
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
	if tunnel {
		c.Tunnel = &intent.Tunnel{Name: "backbone", Hub: "cp", Endpoint: "203.0.113.17:51820", Subnet: "10.68.0.0/24"}
	}
	draft := c
	c, ring, err := s.Prepare(t.Context(), c)
	must(t, err)
	var operator []byte
	wantEndpoint := "192.0.2.10"
	if tunnel {
		wantEndpoint = "10.68.0.1"
		if draft.Tunnel.Peers != nil || draft.Tunnel.Operator != nil || c.NodeAddress("cp") != "10.68.0.1" || len(s.files[tunnelFile]) == 0 {
			t.Fatal("broken tunnel assignment")
		}
		operator, err = s.OperatorKey(c)
		must(t, err)
		defer clear(operator)
		if _, ok := privateProfile(s.files)[tunnelFile]; ok {
			t.Fatal("tunnel private keys leaked into profile")
		}
	}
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
		if c.Cluster.Trust.Pending != stage || !preserved(initial, ring) {
			t.Fatal("bad transition")
		}
		renewed, renewalErr := s.RenewBoot(c)
		if stage == intent.Booting {
			must(t, renewalErr)
			if renewed["recovery"] == ring["recovery"] || !preserved(ring, renewed) || len(ring) != len(renewed) {
				t.Fatal("renewal must change only the ciphertext")
			}
			ring = renewed // Recover the renewed checkpoint on a clean workstation.
		} else if renewalErr == nil {
			t.Fatal("renewed a reservation outside the boot stage")
		}
		files, err := intent.Split(c)
		must(t, err)
		must(t, files.PutKeys(ring))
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
		t.Setenv("CHOMAGE_RECOVERY_IDENTITY", "")
		c, err = config(dir)
		must(t, err)
		supplyPassword(t, pass)
		s, err = Open(dir, c)
		must(t, err)
		checkClientEndpoint(t, s.files["talosconfig"], s.files["kubeconfig"], wantEndpoint)
		for name, b := range reference {
			if !bytes.Equal(b, s.files[name]) {
				t.Fatal("lost credential", name)
			}
		}
		if tunnel {
			key, err := s.OperatorKey(c)
			must(t, err)
			if !bytes.Equal(key, operator) || bytes.Contains(stream.Bytes(), []byte(base64.StdEncoding.EncodeToString(operator))) {
				t.Fatal("operator key lost or exposed in public checkout")
			}
			clear(key)
			if err := checkTunnel(c, s.files); err != nil || c.NodeAddress("cp") != "10.68.0.1" {
				t.Fatal("missing or changed WG identity", err)
			}
			changed := c
			net := *c.Tunnel
			net.Endpoint = "203.0.113.50:51820"
			changed.Tunnel = &net
			if s.matches(changed) || validateCustody(changed, s.files) == nil {
				t.Fatal("tunnel transport was silently retargeted")
			}
			changed.Tunnel = nil
			if s.matches(changed) || validateCustody(changed, s.files) == nil {
				t.Fatal("downgraded into direct mode")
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
			if tunnel {
				if bytes.Contains(data, []byte(base64.StdEncoding.EncodeToString(operator))) {
					t.Fatal("operator private key reached the control plane installer")
				}
				for _, key := range []string{"10.68.0.1", "kind: WireguardConfig", "192.0.2.10", "backendType: vxlan", "listenPort: 51820"} {
					if !bytes.Contains(data, []byte(key)) {
						t.Fatal("missing generated assertion", key)
					}
				}
				for old, replacement := range map[string]string{
					"10.68.0.1": "10.68.0.5", "51820": "51821", "192.0.2.10": "192.0.2.3",
					"vxlan": "host-gw", "wg0": "wg1", "privateKey: ": "privateKey: invalid",
					"subnet: " + r.AdminIPv4.String(): "subnet: 0.0.0.0/0",
				} {
					changed := bytes.ReplaceAll(data, []byte(old), []byte(replacement))
					if bytes.Equal(data, changed) || talosconfig.VerifySingle(c, r.Installer, changed) == nil {
						t.Fatal("accepted changed network field", old)
					}
					clear(changed)
				}
			}
		} else if e == nil || data != nil {
			t.Fatal("machine configuration released outside the boot stage")
		}
		clear(data)
		c, ring, err = s.Advance(c, next, uid)
		must(t, err)
	}
	if tunnel {
		t.Run("worker", func(t *testing.T) { recoverWorker(t, c, s, pass) })
	}
	assertSame(t, stale, f.profile)
}

func preserved(first, next intent.KeySet) bool {
	for name, key := range first {
		if name != "recovery" && next[name] != key {
			return false
		}
	}
	return true
}
