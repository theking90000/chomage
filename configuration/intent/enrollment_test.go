package intent

import (
	"bytes"
	"crypto/ed25519"
	"reflect"
	"slices"
	"strings"
	"testing"

	"filippo.io/age"
	"filippo.io/age/armor"
	"golang.org/x/crypto/ssh"
)

func syntheticHostKey(t *testing.T, seed byte) string {
	t.Helper()
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{seed}, ed25519.SeedSize))
	pub, err := ssh.NewPublicKey(key.Public())
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSuffix(string(ssh.MarshalAuthorizedKey(pub)), "\n")
}

func enrollment(t *testing.T) Config {
	t.Helper()
	c, err := Load(example)
	if err != nil {
		t.Fatal(err)
	}
	c.GitOps = &GitOps{Repository: repository, Branch: "main", SyncNamespace: DefaultSync, WorkloadNamespace: DefaultWorkloads}
	m := c.Machines["beacon"]
	m.Hostname = "beacon-node"
	m.Provisioning = &Provisioning{User: "debian", Port: 2222, HostKey: syntheticHostKey(t, 1), Link: "enp1s0", AdminIPv4: "198.51.100.40/32"}
	c.Machines["beacon"] = m
	return c
}

func TestDraftAndCheckpoints(t *testing.T) {
	unbound := enrollment(t)
	unbound.Cluster.Trust = Trust{}
	unbound.Machines = nil
	f, err := Split(unbound)
	if err != nil {
		t.Fatal(err)
	}
	draft, err := f.Draft()
	if err != nil || len(draft.Machines) != 0 || draft.Validate() == nil || draft.ValidateCredentials() == nil {
		t.Fatal("draft did not isolate unbound state", err)
	}
	if _, err := f.Compile(); err == nil {
		t.Fatal("unbound configuration authorized a live operation")
	}
	for _, phase := range []string{Prepared, Booting, Installing, StartingEtcd} {
		t.Run(phase, func(t *testing.T) {
			c := enrollment(t)
			c.Cluster.Trust.SystemUID = ""
			c.Cluster.Trust.Pending = phase
			f, err := Split(c)
			if err != nil {
				t.Fatal(err)
			}
			got, err := f.Draft()
			if err != nil || !reflect.DeepEqual(got, c) || got.ValidateCredentials() != nil {
				t.Fatal("checkpoint lost required pins", err)
			}
			if got.Validate() == nil {
				t.Fatal("pending state authorized normal reconciliation")
			}
			if live, err := f.Compile(); err == nil || !reflect.DeepEqual(live, Config{}) {
				t.Fatal("pending state compiled for ordinary use")
			}
			c.Cluster.Trust.Pending = ""
			c.Cluster.Trust.SystemUID = "9d1c26df-b04f-4e16-adf5-5bcfaf045d1f"
			if err := f.Put("Cluster", c.Cluster.Name, "ignored.yaml", c.ClusterResource()); err != nil {
				t.Fatal(err)
			}
			live, err := f.Compile()
			if err != nil || !reflect.DeepEqual(live, c) {
				t.Fatal("completed enrollment lost configuration", err)
			}
		})
	}
}

func TestRejectAggregateConfig(t *testing.T) {
	for _, pending := range []string{"", Prepared} {
		c := enrollment(t)
		if pending != "" {
			c.Cluster.Trust.SystemUID, c.Cluster.Trust.Pending = "", pending
		}
		if err := c.ValidateCredentials(); err != nil {
			t.Fatal("invalid fixture", err)
		}
		// Even complete, correctly pinned inputs must use resource documents.
		legacy, err := Encode(map[string]any{
			"schema": "chomage/v1", "cluster": c.Cluster, "machines": c.Machines, "gitops": c.GitOps,
		})
		if err != nil {
			t.Fatal(err)
		}
		reject(t, Files{"input.yaml": legacy})
		reject(t, Files{"input.yaml": append([]byte("layout: files\n"), legacy...)})
		f, err := Split(c)
		if err != nil {
			t.Fatal(err)
		}
		f["other.yaml"] = legacy
		reject(t, f)
	}
}

func TestUnsafeCheckpoints(t *testing.T) {
	for name, edit := range map[string]func(*Config){
		"unknown":          func(c *Config) { c.Cluster.Trust.Pending = "UNPRINTABLE" },
		"already-bound":    func(c *Config) { c.Cluster.Trust.SystemUID = "9d1c26df-b04f-4e16-adf5-5bcfaf045d1f" },
		"no-talos-ca":      func(c *Config) { c.Cluster.Trust.TalosCA = "" },
		"same-ca":          func(c *Config) { c.Cluster.Trust.KubernetesCA = c.Cluster.Trust.TalosCA },
		"no-repo":          func(c *Config) { c.GitOps = nil },
		"other-branch":     func(c *Config) { c.GitOps.Branch = "output" },
		"no-control-plane": func(c *Config) { c.Machines = nil },
		"additional-worker": func(c *Config) {
			m := c.Machines["beacon"]
			m.Role, m.Address, m.Hostname = "worker", "192.0.2.11", "worker"
			m.Identity.UUID, m.Identity.MAC = "59e927e5-2450-46c9-8682-07af5d6e0fd9", "02:00:00:00:00:11"
			c.Machines["worker"] = m
		},
		"retired":              func(c *Config) { c.Retired = map[string]string{"former": "cfed32c6-0580-427c-8e97-2f96d821fa74"} },
		"missing-provisioning": func(c *Config) { m := c.Machines["beacon"]; m.Provisioning = nil; c.Machines["beacon"] = m },
		"missing-hostname":     func(c *Config) { m := c.Machines["beacon"]; m.Hostname = ""; c.Machines["beacon"] = m },
		"wrong-role":           func(c *Config) { m := c.Machines["beacon"]; m.Role = "worker"; c.Machines["beacon"] = m },
	} {
		t.Run(name, func(t *testing.T) {
			c := enrollment(t)
			c.Cluster.Trust.SystemUID, c.Cluster.Trust.Pending = "", Prepared
			edit(&c)
			if err := c.ValidateCredentials(); err == nil || strings.Contains(err.Error(), "UNPRINTABLE") {
				t.Fatal("unsafe credential authorization")
			}
			if c.Validate() == nil {
				t.Fatal("accepted pending state for ordinary access")
			}
		})
	}
}

func TestProvisioning(t *testing.T) {
	c := enrollment(t)
	for _, user := range []string{"root", "debian"} {
		p := c.Machines["beacon"].Provisioning
		p.User = user
		if user == "root" {
			p.Port = 0
		} else {
			p.Port = 2222
		}
		f, err := Split(c)
		if err != nil {
			t.Fatal(err)
		}
		got, err := f.Compile()
		if err != nil || !reflect.DeepEqual(got, c) {
			t.Fatal("lost explicit SSH settings", err)
		}
	}
	for name, edit := range map[string]func(*Provisioning){
		"missing-user":   func(p *Provisioning) { p.User = "" },
		"unknown-user":   func(p *Provisioning) { p.User = "UNPRINTABLE" },
		"missing-pin":    func(p *Provisioning) { p.HostKey = "" },
		"malformed-pin":  func(p *Provisioning) { p.HostKey = "UNPRINTABLE" },
		"comment":        func(p *Provisioning) { p.HostKey += " UNPRINTABLE" },
		"key-options":    func(p *Provisioning) { p.HostKey = "restrict " + p.HostKey },
		"extra-key":      func(p *Provisioning) { p.HostKey += "\n" + p.HostKey },
		"loopback":       func(p *Provisioning) { p.Link = "lo" },
		"oversized-link": func(p *Provisioning) { p.Link = strings.Repeat("x", 16) },
		"unsafe-link":    func(p *Provisioning) { p.Link = "eth0;false" },
		"no-admin":       func(p *Provisioning) { p.AdminIPv4 = "" },
		"broad-admin":    func(p *Provisioning) { p.AdminIPv4 = "198.51.100.40/24" },
		"no-cidr":        func(p *Provisioning) { p.AdminIPv4 = "198.51.100.40" },
		"noncanonical":   func(p *Provisioning) { p.AdminIPv4 = "198.51.100.040/32" },
		"v6-admin":       func(p *Provisioning) { p.AdminIPv4 = "2001:db8::40/128" },
		"local-admin":    func(p *Provisioning) { p.AdminIPv4 = "127.0.0.1/32" },
	} {
		t.Run(name, func(t *testing.T) {
			c := enrollment(t)
			f, err := Split(c)
			if err != nil {
				t.Fatal(err)
			}
			m := c.Machines["beacon"]
			edit(m.Provisioning)
			raw, err := Encode(NewResource("Machine", "beacon", m))
			if err != nil {
				t.Fatal(err)
			}
			path, _ := f.Lookup("Machine", "beacon")
			f[path] = raw
			reject(t, f)
		})
	}
	for _, bad := range []string{"port: 65536", "port: -1", "port: UNPRINTABLE", "privateKey: UNPRINTABLE"} {
		f, err := Split(c)
		if err != nil {
			t.Fatal(err)
		}
		path, _ := f.Lookup("Machine", "beacon")
		f[path] = bytes.Replace(f[path], []byte("port: 2222"), []byte(bad), 1)
		reject(t, f)
	}
}

func testArchive(t *testing.T) Keyring {
	t.Helper()
	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	armored := armor.NewWriter(&buf)
	writer, err := age.Encrypt(armored, id.Recipient())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = writer.Write([]byte("disposable test content")); err != nil {
		t.Fatal(err)
	}
	if writer.Close() != nil || armored.Close() != nil {
		t.Fatal("failed to finish synthetic archive")
	}
	return Keyring{PublicKeys: map[string]string{"machine": syntheticHostKey(t, 1), "flux": syntheticHostKey(t, 2)},
		SOPSRecipient: id.Recipient().String(), Encrypted: buf.String()}
}

func TestKeyringIsSeparateFromPublicConfig(t *testing.T) {
	want, f := splitFixture(t)
	key := testArchive(t)
	data, err := Encode(NewResource("Keyring", "workshop", key))
	if err != nil {
		t.Fatal(err)
	}
	path, _ := f.Lookup("Machine", "beacon")
	machine := f[path]
	prefix := slices.Concat([]byte("# Preserve this archive exactly.\n"), data, []byte("---\n"))
	f[path] = slices.Concat(prefix, machine)
	got, err := f.Compile()
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal("public config must omit keyring material", err)
	}
	found, err := f.Keyring("workshop")
	if err != nil || found == nil || !reflect.DeepEqual(*found, key) {
		t.Fatal("failed to find embedded keyring", err)
	}
	if k, err := f.Keyring("wrong"); err == nil || k != nil {
		t.Fatal("wrong cluster retrieved a keyring")
	}
	// A public edit in the same stream must leave the archive bytes intact.
	updated := want.Machines["beacon"]
	updated.Hostname = "beacon-node"
	if err := f.Put("Machine", "beacon", "unused.yaml", updated); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(f[path], prefix) {
		t.Fatal("an adjacent resource edit rewrote the Keyring")
	}
	if got, err := f.Compile(); err != nil || !reflect.DeepEqual(got.Machines["beacon"], updated) {
		t.Fatal("adjacent machine edit was lost", err)
	}
	for name, edit := range map[string]func(*Keyring){
		"recipient":    func(k *Keyring) { k.SOPSRecipient = "UNPRINTABLE" },
		"no-machine":   func(k *Keyring) { delete(k.PublicKeys, "machine") },
		"unknown-role": func(k *Keyring) { k.PublicKeys["other"] = "UNPRINTABLE" },
		"reused":       func(k *Keyring) { k.PublicKeys["dashboard"] = k.PublicKeys["machine"] },
		"bad-key":      func(k *Keyring) { k.PublicKeys["machine"] = "UNPRINTABLE" },
		"plaintext":    func(k *Keyring) { k.Encrypted = "UNPRINTABLE" },
		"truncated":    func(k *Keyring) { k.Encrypted = k.Encrypted[:len(k.Encrypted)/2] },
	} {
		t.Run(name, func(t *testing.T) {
			_, files := splitFixture(t)
			k := testArchive(t)
			edit(&k)
			if err := files.Put("Keyring", "workshop", "strange/name.yaml", k); err != nil {
				t.Fatal(err)
			}
			reject(t, files)
			if found, err := files.Keyring("workshop"); err == nil || found != nil || strings.Contains(err.Error(), "UNPRINTABLE") {
				t.Fatal("bad keyring exposed sensitive data")
			}
		})
	}
	other, err := Encode(NewResource("Keyring", "other", key))
	if err != nil {
		t.Fatal(err)
	}
	f["other.yaml"] = other
	reject(t, f)
	f[path] = machine // Only the other cluster retains a keyring.
	reject(t, f)
}
