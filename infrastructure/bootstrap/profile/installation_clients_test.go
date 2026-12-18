package profile

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"errors"
	"maps"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"go.yaml.in/yaml/v3"
	"golang.org/x/crypto/ssh"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
)

func checkpointCopy(t *testing.T, c intent.Config, ring intent.Keyring) string {
	t.Helper()
	files, err := intent.Split(c)
	must(t, err)
	must(t, files.Put("Keyring", fixtureName, "private.yaml", ring))
	root := t.TempDir()
	for name, data := range files {
		store(t, filepath.Join(root, name), data)
	}
	return root
}

func TestInstallationNoImplicitRenewal(t *testing.T) {
	f, c, _, expiry := nativeDraft(t, "", false)
	reject := func(Reissued) bool {
		t.Fatal("unexpected authorization request")
		return false
	}
	original := capture(t, f.root, f.profile)
	s, err := OpenInstallation(t.Context(), f.root, c, reject)
	must(t, err)
	must(t, s.Verify(f.root, c))
	if len(s.pending) != 0 || s.temp != "" {
		t.Fatal("renewed a current pair or projected a profile")
	}
	s.Close()
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(time.Until(expiry.Add(time.Hour)))
		if got, err := Open(f.root, c); err == nil || got != nil {
			t.Fatal("ordinary unlock accepted expired clients")
		}
		if got, err := OpenRuntime(t.Context(), f.root, c, reject); err == nil || got != nil {
			t.Fatal("runtime accepted an installation")
		}
		stale := c
		stale.Cluster.Flux = "v2.10.1"
		if got, err := OpenInstallation(t.Context(), f.root, stale, reject); err == nil || got != nil {
			t.Fatal("stale checkout accepted")
		}
		for _, mode := range []string{"nil", "denied", "cancelled", "cancelled-during-review"} {
			ctx, cancel := context.WithCancel(t.Context())
			calls := 0
			allow := func(Reissued) bool {
				calls++
				if mode == "cancelled-during-review" {
					cancel()
				}
				return mode != "denied"
			}
			if mode == "nil" {
				allow = nil
			}
			if mode == "cancelled" {
				cancel()
			}
			got, err := OpenInstallation(ctx, f.root, c, allow)
			if err == nil || got != nil || ctx.Err() != nil && !errors.Is(err, ctx.Err()) ||
				(calls == 1) != (mode == "denied" || mode == "cancelled-during-review") {
				t.Fatal("failed to respect cancellation or approval", mode)
			}
			cancel()
		}
		assertSame(t, original, f.root, f.profile)
		path := f.keyringPath(t)
		old := load(t, path)
		// Even a new encryption of identical credentials is a different
		// reservation. Refuse changes during approval and before dispatch.
		swap := func(Reissued) bool {
			f.replaceArchive(t, func(map[string][]byte) {})
			return true
		}
		if got, err := OpenInstallation(t.Context(), f.root, c, swap); !errors.Is(err, errCheckpoint) || got != nil {
			t.Fatal("archive changed during approval")
		}
		store(t, path, old)
		s, err := OpenInstallation(t.Context(), f.root, c, func(Reissued) bool { return true })
		must(t, err)
		defer s.Close()
		must(t, s.Verify(f.root, c))
		swap(Reissued{})
		if s.Verify(f.root, c) == nil {
			t.Fatal("session trusted another reservation")
		}
		store(t, path, old)
		must(t, s.Verify(f.root, c))
		replacement := s.pending["talosconfig"]
		archived := s.files["talosconfig"]
		s.Close()
		for _, b := range [][]byte{replacement, archived} {
			if len(b) == 0 || !bytes.Equal(b, make([]byte, len(b))) {
				t.Fatal("close retained staged or archived credentials")
			}
		}
	})
}

// Replace a native leaf with another validly signed leaf without changing
// the authority, endpoints, profile labels, or other credentials.
func changeInstallationLeaf(t *testing.T, c intent.Config, files map[string][]byte, talos bool, edit func(*x509.Certificate)) {
	t.Helper()
	var export talosSecrets
	must(t, yaml.Unmarshal(files["talos-secrets.yaml"], &export))
	name := "kubeconfig"
	ca := export.Certs.K8s.signingPair(c.Cluster.Trust.KubernetesCA)
	if talos {
		name = "talosconfig"
		ca = export.Certs.OS.signingPair(c.Cluster.Trust.TalosCA)
	}
	client, err := originalClient(files[name], ca, c.Cluster.Name, talos, time.Now())
	must(t, err)
	template := roleTemplate(talos, true)
	template.Subject = client.leaf.Subject
	template.NotBefore, template.NotAfter = client.leaf.NotBefore, client.leaf.NotAfter
	edit(template)
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	defer clear(key)
	crt, err := x509.CreateCertificate(rand.Reader, template, ca.Leaf, pub, ca.PrivateKey)
	must(t, err)
	client.cert.SetString(encodedPEM("CERTIFICATE", crt))
	client.key.SetString(encodedKey(t, key))
	files[name], err = yaml.Marshal(&client.doc)
	must(t, err)
}

func TestInstallationHistoricalIdentity(t *testing.T) {
	f, c, ring, expiry := nativeDraft(t, "", true)
	path := f.keyringPath(t)
	base := load(t, path)
	reject := func(t *testing.T, root string, candidate intent.Config) {
		t.Helper()
		before := capture(t, root, f.profile)
		s, err := OpenInstallation(t.Context(), root, candidate, func(Reissued) bool {
			t.Fatal("invalid historical evidence reached approval")
			return true
		})
		if err == nil || s != nil {
			t.Fatal("invalid historical evidence accepted")
		}
		assertSame(t, before, root, f.profile)
	}
	bad := c
	bad.Machines = maps.Clone(c.Machines)
	m := bad.Machines["cp"]
	m.Identity.Disk = "/dev/vdb"
	bad.Machines["cp"] = m
	reject(t, checkpointCopy(t, bad, ring), bad)
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(time.Until(expiry.Add(2 * time.Hour)))
		for _, variant := range []string{
			"Talos role", "Kubernetes group", "Kubernetes subject", "non-overlap", "renamed context",
			"namespace", "extra node", "worker endpoint", "physical Talos", "physical Kubernetes",
			"no signatures", "partial clients", "wrong signer", "missing tunnel",
		} {
			store(t, path, base)
			f.replaceArchive(t, func(files map[string][]byte) {
				replace := func(key, old, updated string) {
					t.Helper()
					got := bytes.ReplaceAll(files[key], []byte(old), []byte(updated))
					if bytes.Equal(files[key], got) {
						t.Fatal("fixture mismatch", variant)
					}
					files[key] = got
				}
				switch variant {
				case "Talos role":
					changeInstallationLeaf(t, c, files, true, func(cert *x509.Certificate) {
						cert.Subject.Organization = []string{"os:reader"}
					})
				case "Kubernetes group":
					changeInstallationLeaf(t, c, files, false, func(cert *x509.Certificate) {
						cert.Subject.Organization = []string{"system:masters", "extra"}
					})
				case "Kubernetes subject":
					changeInstallationLeaf(t, c, files, false, func(cert *x509.Certificate) {
						cert.Subject.CommonName = "other"
					})
				case "non-overlap":
					changeInstallationLeaf(t, c, files, false, func(cert *x509.Certificate) {
						cert.NotBefore, cert.NotAfter = expiry, expiry.Add(time.Hour)
					})
					// The separate historical clocks used for imported clients
					// would accept this impossible native installation pair.
					must(t, observe.CheckProfilesAt(c, files["talosconfig"], files["kubeconfig"],
						expiry.Add(-time.Hour), expiry.Add(time.Minute)))
				case "renamed context":
					replace("kubeconfig", "admin@"+fixtureName, "other@"+fixtureName)
				case "namespace":
					replace("kubeconfig", "namespace: default", "namespace: other")
				case "extra node":
					replace("talosconfig", "endpoints:", "nodes: [10.68.0.1]\n        endpoints:")
				case "worker endpoint":
					replace("kubeconfig", "10.68.0.1", "10.68.0.2")
				case "physical Talos":
					replace("talosconfig", "10.68.0.1", "192.0.2.10")
				case "physical Kubernetes":
					replace("kubeconfig", "10.68.0.1", "192.0.2.10")
				case "no signatures":
					delete(files, "talos-secrets.yaml")
				case "partial clients":
					delete(files, "talosconfig")
				case "wrong signer":
					files["talos-secrets.yaml"] = f.secrets
				case "missing tunnel":
					delete(files, tunnelFile)
				}
			})
			reject(t, f.root, c)
		}
		store(t, path, base)
		// If only Talos expired, the original valid Kubernetes client
		// must survive approval and sealing byte for byte.
		f.replaceArchive(t, func(files map[string][]byte) {
			changeInstallationLeaf(t, c, files, false, func(cert *x509.Certificate) {
				cert.NotAfter = time.Now().Add(time.Hour)
			})
		})
		s, err := OpenInstallation(t.Context(), f.root, c, func(plan Reissued) bool {
			return plan.Talos && !plan.Kubernetes && plan.Expires.Equal(time.Now().Add(time.Hour))
		})
		must(t, err)
		defer s.Close()
		must(t, s.Verify(f.root, c))
		if len(s.pending) != 1 || s.pending["talosconfig"] == nil {
			t.Fatal("unchanged credentials were restaged")
		}
		original := bytes.Clone(s.files["kubeconfig"])
		defer clear(original)
		// Even a failure inside the sealing validator must preserve both
		// the original session and the option to retry a good checkpoint.
		pending := s.pending["talosconfig"]
		pending[0] ^= 1
		if _, _, err = s.Advance(c, intent.Booting, ""); err == nil {
			t.Fatal("sealed an invalid replacement")
		}
		pending[0] ^= 1
		must(t, s.Verify(f.root, c))
		next, ring, err := s.Advance(c, intent.Booting, "")
		must(t, err)
		must(t, s.Verify(checkpointCopy(t, next, ring), next))
		if !bytes.Equal(s.files["kubeconfig"], original) {
			t.Fatal("unexpired Kubernetes client changed")
		}
	})
}

func nativeDraft(t *testing.T, password string, tunnel bool) (*fixture, intent.Config, intent.Keyring, time.Time) {
	t.Helper()
	if _, err := exec.LookPath("talosctl"); err != nil {
		t.Skip("requires local talosctl")
	}
	f := newFixture(t)
	c, err := config(f.root)
	must(t, err)
	m := c.Machines["cp"]
	host, _, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	pub, err := ssh.NewPublicKey(host)
	must(t, err)
	m.Hostname, m.Firmware = "cp", "bios"
	m.Provisioning = &intent.Provisioning{User: "debian", Port: 22, HostKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub))), Link: "ens3", AdminIPv4: "198.51.100.40/32"}
	c.Machines["cp"] = m
	if tunnel {
		c.Tunnel = &intent.Tunnel{Name: "backbone", Hub: "cp", Endpoint: "203.0.113.17:51820", Subnet: "10.68.0.0/24"}
	}
	mode := "key"
	if password != "" {
		mode = "passphrase"
		supplyPassword(t, password)
	}
	s, first, err := New(t.Context(), t.TempDir(), c, mode, InitialKeys{Publisher: true})
	must(t, err)
	s.Close()
	draft := checkpointCopy(t, c, first)
	f.cleanHome(t)
	if password != "" {
		t.Setenv("CHOMAGE_RECOVERY_IDENTITY", "")
		supplyPassword(t, password)
	}
	original := capture(t, draft, f.profile)
	s, err = OpenInstallation(t.Context(), draft, c, func(Reissued) bool {
		t.Fatal("attempted to issue clients before the first enrollment")
		return false
	})
	must(t, err)
	defer s.Close()
	must(t, s.Verify(draft, c))
	if s.temp != "" || s.files["talosconfig"] != nil || len(s.pending) != 0 {
		t.Fatal("unlocking a fresh draft created credentials")
	}
	c, ring, err := s.Prepare(t.Context(), c)
	must(t, err)
	assertSame(t, original, draft, f.profile)
	end := outputLeaf(t, s.files["talosconfig"], true).NotAfter
	if later := outputLeaf(t, s.files["kubeconfig"], false).NotAfter; later.After(end) {
		end = later
	}
	f.root = checkpointCopy(t, c, ring)
	must(t, s.Verify(f.root, c))
	return f, c, ring, end
}

func TestInstallationNativeExpiry(t *testing.T) {
	if testing.Short() {
		t.Skip("full-cost passphrase derivations")
	}
	password := rand.Text()
	f, c, _, expiry := nativeDraft(t, password, true)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	before := capture(t, home, f.profile)
	root := f.root
	var operator []byte
	defer func() { clear(operator) }()
	// Advance this test's clock to require fresh approval independently
	// at each phase, including between the hub and a new worker.
	synctest.Test(t, func(t *testing.T) {
		const uid = "9ccf66eb-8197-495a-8a46-41edefb7b17e"
		retried := false
		for _, stage := range []string{
			intent.Prepared, intent.Booting, intent.Booting, intent.Installing, intent.StartingEtcd,
			"", intent.Prepared, intent.Booting, intent.Installing,
		} {
			if c.Cluster.Trust.Pending != stage {
				t.Fatal("unexpected installation phase")
			}
			time.Sleep(time.Until(expiry.Add(time.Hour)))
			original := capture(t, root)
			supplyPassword(t, password)
			calls := 0
			s, err := OpenInstallation(t.Context(), root, c, func(plan Reissued) bool {
				calls++
				expiry = plan.Expires
				return plan.Talos && plan.Kubernetes && expiry.Equal(time.Now().Add(24*time.Hour))
			})
			must(t, err)
			defer s.Close()
			if calls != 1 || s.temp != "" || len(s.pending) != 2 {
				t.Fatal("wrong consent count or implicit installation")
			}
			current, err := s.OperatorKey(c)
			must(t, err)
			if operator == nil {
				operator = bytes.Clone(current)
			}
			if len(current) != 32 || !bytes.Equal(current, operator) {
				t.Fatal("operator identity changed across expired installation checkpoints")
			}
			clear(current)
			must(t, s.Verify(root, c))
			assertSame(t, original, root)
			next := maps.Clone(s.pending)
			old := maps.Clone(s.files)
			path, err := s.Runtime()
			must(t, err)
			tc := load(t, filepath.Join(path, "talosconfig"))
			kc := load(t, filepath.Join(path, "kubeconfig"))
			must(t, observe.CheckProfiles(c, tc, kc))
			if !bytes.Equal(tc, next["talosconfig"]) || !bytes.Equal(kc, next["kubeconfig"]) {
				t.Fatal("temporary projection did not use approved replacements")
			}
			clear(tc)
			clear(kc)
			for _, name := range []string{"talos-secrets.yaml", tunnelFile, "ssh", "authority.json"} {
				absent(t, filepath.Join(path, name))
			}
			if _, _, err = s.Advance(c, "invalid", ""); err == nil {
				t.Fatal("invalid transition consumed a renewal")
			}
			must(t, s.Verify(root, c))
			var ring intent.Keyring
			switch stage {
			case intent.Prepared:
				c, ring, err = s.Advance(c, intent.Booting, "")
			case intent.Booting:
				if !retried {
					ring, err = s.RenewBoot(c)
					retried = true
				} else {
					c, ring, err = s.Advance(c, intent.Installing, "")
				}
			case intent.Installing:
				if c.Cluster.Trust.Joining == "" {
					c, ring, err = s.Advance(c, intent.StartingEtcd, "")
				} else {
					c, ring, err = s.Advance(c, "", uid)
				}
			case intent.StartingEtcd:
				c, ring, err = s.Advance(c, "", uid)
			case "":
				worker := c.Machines["cp"]
				worker.Hostname, worker.Address, worker.Role = "arm", "192.168.10.11", "worker"
				worker.Arch, worker.Firmware = "arm64", "uefi"
				worker.Identity.UUID, worker.Identity.MAC = "59e927e5-2450-46c9-8682-07af5d6e0fd9", "02:00:00:00:00:11"
				p := *worker.Provisioning
				p.AdminIPv4 = "192.168.10.1/32"
				worker.Provisioning = &p
				c, ring, err = s.PrepareWorker(t.Context(), c, worker, "203.0.113.201")
			}
			must(t, err)
			assertSame(t, original, root)
			if len(s.pending) != 0 || s.Verify(root, c) == nil {
				t.Fatal("old checkpoint accepted after successful reseal")
			}
			for name, updated := range next {
				if !bytes.Equal(updated, s.files[name]) || !bytes.Equal(old[name], make([]byte, len(old[name]))) {
					t.Fatal("superseded client retained or wrong replacement sealed")
				}
			}
			root = checkpointCopy(t, c, ring)
			must(t, s.Verify(root, c))
			s.Close()
			absent(t, filepath.Dir(path))
			if stage == intent.StartingEtcd {
				must(t, c.Validate())
				c.Machines["arm"] = intent.Machine{Role: "worker", Address: "192.168.10.11"}
				root = checkpointCopy(t, c, ring)
			}
		}
		must(t, c.Validate())
		if c.Cluster.Trust.SystemUID != uid || c.Cluster.Trust.Joining != "" || c.NeedsInstallation() {
			t.Fatal("did not finish the intended installation")
		}
		supplyPassword(t, password)
		bound, err := Open(root, c)
		must(t, err)
		bound.Close()
		supplyPassword(t, password)
		runtime, err := OpenRuntime(t.Context(), root, c, nil)
		must(t, err)
		key, err := runtime.OperatorKey(c)
		must(t, err)
		runtime.Close()
		if !bytes.Equal(key, operator) {
			t.Fatal("bound runtime did not recover an independent operator key copy")
		}
		clear(key)
		if session, err := OpenInstallation(t.Context(), root, c, nil); session != nil || err == nil {
			t.Fatal("fully bound cluster entered installation renewal")
		}
	})
	assertSame(t, before, home, f.profile)
}

func checkClientEndpoint(t *testing.T, tc, kc []byte, want string) {
	t.Helper()
	var talos, kube yaml.Node
	must(t, yaml.Unmarshal(tc, &talos))
	must(t, yaml.Unmarshal(kc, &kube))
	context := field(field(talos.Content[0], "contexts"), fixtureName)
	cluster := field(onlyItem(kube.Content[0], "clusters"), "cluster")
	if !equalString(onlyItem(context, "endpoints"), want) || field(context, "nodes") != nil ||
		!equalString(field(cluster, "server"), "https://"+want+":6443") {
		t.Fatal("client endpoint changed during recovery")
	}
}

func TestReissueKeepsEnrolledAPIAddress(t *testing.T) {
	for _, mode := range []string{"operator", "legacy"} {
		t.Run(mode, func(t *testing.T) {
			f, c, ring, expiry := nativeDraft(t, "", mode == "operator")
			want := "10.68.0.1"
			if mode == "legacy" {
				// Reconstruct a pre-operator Tunnel around a native physical
				// client pair, with only the machine key in its archive.
				want = "192.0.2.10"
				s, err := Open(f.root, c)
				must(t, err)
				defer s.Close()
				private, public, err := newTunnelKey()
				must(t, err)
				defer clear(private)
				n := intent.Tunnel{Name: "backbone", Hub: "cp", Endpoint: "203.0.113.17:51820", Subnet: "10.68.0.0/24"}
				c.Tunnel, err = n.WithPeer("cp", public, "")
				must(t, err)
				s.files[tunnelFile], err = json.Marshal(map[string][]byte{c.Machines["cp"].Identity.UUID: private})
				must(t, err)
				s.files["authority.json"] = authority(c)
				ring, err = sealed(c, s.box, s.files)
				must(t, err)
				s.Close()
			}
			root := checkpointCopy(t, c, ring)
			synctest.Test(t, func(t *testing.T) {
				time.Sleep(time.Until(expiry.Add(time.Hour)))
				approve := func(plan Reissued) bool { return plan.Talos && plan.Kubernetes }
				s, err := OpenInstallation(t.Context(), root, c, approve)
				must(t, err)
				defer s.Close()
				checkClientEndpoint(t, s.files["talosconfig"], s.files["kubeconfig"], want)
				checkClientEndpoint(t, s.pending["talosconfig"], s.pending["kubeconfig"], want)
				for _, stage := range []string{intent.Booting, intent.Installing, intent.StartingEtcd, ""} {
					uid := ""
					if stage == "" {
						uid = "9ccf66eb-8197-495a-8a46-41edefb7b17e"
					}
					c, ring, err = s.Advance(c, stage, uid)
					must(t, err)
				}
				s.Close()
				bound := checkpointCopy(t, c, ring)
				before := capture(t, bound, f.profile)
				time.Sleep(25 * time.Hour)
				runtime, err := OpenRuntime(t.Context(), bound, c, approve)
				must(t, err)
				defer runtime.Close()
				checkClientEndpoint(t, runtime.files["talosconfig"], runtime.files["kubeconfig"], want)
				out := filepath.Join(t.TempDir(), "reissued")
				_, err = Reissue(t.Context(), bound, out)
				must(t, err)
				absent(t, filepath.Join(out, tunnelFile))
				absent(t, filepath.Join(out, "talos-secrets.yaml"))
				tc := load(t, filepath.Join(out, "talosconfig"))
				kc := load(t, filepath.Join(out, "kubeconfig"))
				defer clear(tc)
				defer clear(kc)
				checkClientEndpoint(t, tc, kc, want)
				must(t, observe.CheckProfiles(c, tc, kc))
				assertSame(t, before, bound, f.profile)

				// Neither archive format may silently switch to the other's
				// address, even if both files agree and the leaves are valid.
				other := "192.0.2.10"
				if mode == "legacy" {
					other = "10.68.0.1"
				}
				f.root = checkpointCopy(t, c, ring)
				f.replaceArchive(t, func(files map[string][]byte) {
					for _, file := range []string{"talosconfig", "kubeconfig"} {
						files[file] = bytes.ReplaceAll(files[file], []byte(want), []byte(other))
					}
				})
				if got, err := OpenRuntime(t.Context(), f.root, c, func(Reissued) bool {
					t.Fatal("retargeted clients reached authorization")
					return false
				}); err == nil || got != nil {
					t.Fatal("retargeted runtime session accepted")
				}
				bad := filepath.Join(t.TempDir(), "invalid")
				if _, err := Reissue(t.Context(), f.root, bad); err == nil {
					t.Fatal("retargeted export accepted")
				}
				absent(t, bad)
			})
		})
	}
}
