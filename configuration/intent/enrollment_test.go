package intent

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"filippo.io/age"
	"golang.org/x/crypto/ssh"

	"github.com/theking90000/chomage/applications/core/api"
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
	c.GitOps = &coreapi.GitOps{Repository: repository, Branch: "main"}
	m := c.Machines["beacon"]
	m.Hostname = "beacon-node"
	m.Provisioning = &coreapi.Provisioning{Address: "192.0.2.10", User: "debian", Port: 2222, HostKey: syntheticHostKey(t, 1), Link: "enp1s0", AdminIPv4: "198.51.100.40/32"}
	c.Machines["beacon"] = m
	return c
}

func TestOfflineInstallationProjections(t *testing.T) {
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
	for _, phase := range []string{Prepared, Installing, StartingEtcd} {
		t.Run(phase, func(t *testing.T) {
			c := enrollment(t)
			f, err := Split(c)
			if err != nil {
				t.Fatal(err)
			}
			c.Cluster.Trust.SystemUID = ""
			c.Cluster.Trust.Pending = phase
			if _, err := Split(c); err == nil {
				t.Fatal("serialized an installation operation")
			}
			// Old unkeyed test data remains readable as an offline draft.
			if err := f.Put("Cluster", c.Cluster.Name, RootFile, offlineCluster{c.ClusterResource(), c.Cluster.Trust}); err != nil {
				t.Fatal(err)
			}
			got, err := f.Draft()
			if err != nil || !reflect.DeepEqual(got, c) || got.ValidateCredentials() != nil {
				t.Fatal("offline projection lost required pins", err)
			}
			if got.Validate() == nil {
				t.Fatal("pending state authorized normal reconciliation")
			}
			if live, err := f.Compile(); err == nil || !reflect.DeepEqual(live, Config{}) {
				t.Fatal("pending state compiled for ordinary use")
			}
		})
	}
}

func TestRejectAggregateConfig(t *testing.T) {
	for _, pending := range []string{"", Prepared} {
		c := enrollment(t)
		f, err := Split(c)
		if err != nil {
			t.Fatal(err)
		}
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
		f["other.yaml"] = legacy
		reject(t, f)
	}
}

func TestUnsafeInstallationProjections(t *testing.T) {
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
	for name, edit := range map[string]func(*coreapi.Provisioning){
		"missing-address": func(p *coreapi.Provisioning) { p.Address = "" },
		"unknown-user":    func(p *coreapi.Provisioning) { p.User = "UNPRINTABLE" },
		"invalid-address": func(p *coreapi.Provisioning) { p.Address = "127.0.0.1" },
		"malformed-pin":   func(p *coreapi.Provisioning) { p.HostKey = "UNPRINTABLE" },
		"comment":         func(p *coreapi.Provisioning) { p.HostKey += " UNPRINTABLE" },
		"key-options":     func(p *coreapi.Provisioning) { p.HostKey = "restrict " + p.HostKey },
		"extra-key":       func(p *coreapi.Provisioning) { p.HostKey += "\n" + p.HostKey },
		"loopback":        func(p *coreapi.Provisioning) { p.Link = "lo" },
		"oversized-link":  func(p *coreapi.Provisioning) { p.Link = strings.Repeat("x", 16) },
		"unsafe-link":     func(p *coreapi.Provisioning) { p.Link = "eth0;false" },
		"broad-admin":     func(p *coreapi.Provisioning) { p.AdminIPv4 = "198.51.100.40/24" },
		"no-cidr":         func(p *coreapi.Provisioning) { p.AdminIPv4 = "198.51.100.40" },
		"noncanonical":    func(p *coreapi.Provisioning) { p.AdminIPv4 = "198.51.100.040/32" },
		"v6-admin":        func(p *coreapi.Provisioning) { p.AdminIPv4 = "2001:db8::40/128" },
		"local-admin":     func(p *coreapi.Provisioning) { p.AdminIPv4 = "127.0.0.1/32" },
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

func testKeys(t *testing.T) coreapi.KeySet {
	t.Helper()
	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	keys := coreapi.KeySet{}
	for name, typ := range map[string]string{"master": "age", "operator": "age", "machine": "ssh", "git-bootstrap": "ssh", "git-reader": "ssh", "git-writer": "ssh", "private-data": "wireguard"} {
		var buf bytes.Buffer
		writer, err := age.Encrypt(&buf, id.Recipient())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write([]byte(name)); err != nil || writer.Close() != nil {
			t.Fatal("synthetic encryption failed")
		}
		keys[name] = coreapi.Key{Type: typ, Encrypted: base64.StdEncoding.EncodeToString(buf.Bytes())}
	}
	return keys
}

func keyDoc(t *testing.T, name string, k coreapi.Key) []byte {
	t.Helper()
	data, err := Encode(NewResource("Key", name, k))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func declarations(t *testing.T) (Config, Files) {
	t.Helper()
	c := enrollment(t)
	c.Cluster.Trust = Trust{}
	c.ClusterMembers = map[string]coreapi.ClusterMember{"primary": {Machine: "beacon", Role: "controlplane"}}
	f, err := Split(c)
	if err != nil {
		t.Fatal(err)
	}
	return c, f
}

func TestEncryptedInstancesRejectOfflineFields(t *testing.T) {
	c, f := declarations(t)
	if err := f.PutKeys(testKeys(t)); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ path, field string }{
		{RootFile, "trust: {}"}, {RootFile, "trust: {pending: installing}"}, {"machine-beacon.yaml", "role: ''"}, {"machine-beacon.yaml", "role: controlplane"},
		{"clustermember-primary.yaml", "cluster: workshop"},
	} {
		edited := maps.Clone(f)
		edited[test.path] = bytes.Replace(edited[test.path], []byte("spec:\n"), []byte("spec:\n  "+test.field+"\n"), 1)
		reject(t, edited)
	}
	c.Cluster.Trust = enrollment(t).Cluster.Trust
	doc, err := Encode(NewResource("Cluster", c.Cluster.Name, c.ClusterResource()))
	if err != nil || bytes.Contains(doc, []byte("trust:")) {
		t.Fatal("exported runtime trust", err)
	}
}

func TestKeysAreIndependentOfPublicConfig(t *testing.T) {
	want, f := declarations(t)
	if got, err := f.Keys(); err != nil || got != nil {
		t.Fatal("unexpected keys", err)
	}
	keys := testKeys(t)
	if err := f.PutKeys(keys); err != nil {
		t.Fatal(err)
	}
	if got, err := f.Keys(); err != nil || !maps.Equal(got, keys) {
		t.Fatal("incomplete Key set", err)
	}
	if got, err := f.Draft(); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal("public config must omit Key material", err)
	}
	data := f[KeysFile]
	if bytes.Count(data, []byte("\n---\n")) != len(keys)-1 {
		t.Fatal("expected a single YAML stream")
	}
	second := Files{}
	if err := second.PutKeys(keys); err != nil || !bytes.Equal(second[KeysFile], data) {
		t.Fatal("unstable Key order", err)
	}
	missing := maps.Clone(keys)
	delete(missing, "private-data")
	if err := f.PutKeys(missing); err == nil || !bytes.Equal(f[KeysFile], data) {
		t.Fatal("omission allowed implicit deletion")
	}
}

func TestPutKeysPreservesAdjacentResources(t *testing.T) {
	_, f := splitFixture(t)
	keys := testKeys(t)
	path, _ := f.Lookup("Machine", "beacon")
	sep := []byte("---\n")
	operator := slices.Concat([]byte("# Preserve this Key exactly.\n"), keyDoc(t, "operator", keys["operator"]))
	prefix := slices.Concat(f[path], sep)
	f[path] = slices.Concat(prefix, keyDoc(t, "master", keys["master"]), sep, operator)
	f["other.yaml"] = keyDoc(t, "machine", keys["machine"])
	initial := f[path]
	unchanged := coreapi.KeySet{"machine": keys["machine"], "master": keys["master"], "operator": keys["operator"]}
	if err := f.PutKeys(unchanged); err != nil || !bytes.Equal(initial, f[path]) {
		t.Fatal("no-op rewrote documents", err)
	}
	update := testKeys(t)
	keys["master"], keys["machine"] = update["master"], update["machine"]
	if err := f.PutKeys(keys); err != nil {
		t.Fatal(err)
	}
	if f[KeysFile] != nil || !bytes.HasPrefix(f[path], prefix) || !bytes.Contains(f[path], operator) ||
		!bytes.Contains(f[path], keyDoc(t, "git-bootstrap", keys["git-bootstrap"])) || !bytes.Equal(f["other.yaml"], keyDoc(t, "machine", keys["machine"])) {
		t.Fatal("changed a neighbor or misplaced new keys")
	}
	if got, err := f.Keys(); err != nil || !maps.Equal(got, keys) {
		t.Fatal("failed to find embedded Key resources", err)
	}
}

func TestPutKeysRespectsExistingFileAndLimits(t *testing.T) {
	want, f := declarations(t)
	first := bytes.TrimSuffix(f[RootFile], []byte("\n"))
	f[KeysFile] = first
	delete(f, RootFile)
	keys := testKeys(t)
	if err := f.PutKeys(keys); err != nil || !bytes.HasPrefix(f[KeysFile], first) {
		t.Fatal("lost the Cluster already in keys.yaml", err)
	}
	if got, err := f.Draft(); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal("existing cluster changed", err)
	}
	before := maps.Clone(f)
	for i := 0; i < MaxFiles; i++ {
		keys[fmt.Sprintf("extra-%d", i)] = keys["master"]
	}
	if err := f.PutKeys(keys); err == nil || !reflect.DeepEqual(f, before) {
		t.Fatal("accepted excessive documents or changed input")
	}
}

func TestKeyRejections(t *testing.T) {
	base := testKeys(t)
	for name, edit := range map[string]func(coreapi.KeySet){
		"recipient":          func(k coreapi.KeySet) { k["operator"] = k["machine"] },
		"missing-machine":    func(k coreapi.KeySet) { delete(k, "machine") },
		"missing-recovery":   func(k coreapi.KeySet) { delete(k, "master") },
		"missing-operator":   func(k coreapi.KeySet) { delete(k, "operator") },
		"unknown-type":       func(k coreapi.KeySet) { k["git-reader"] = coreapi.Key{"UNPRINTABLE", k["git-reader"].Encrypted} },
		"third-age-identity": func(k coreapi.KeySet) { k["other"] = k["master"] },
		"plaintext":          func(k coreapi.KeySet) { k["master"] = coreapi.Key{Encrypted: "UNPRINTABLE"} },
		"truncated":          func(k coreapi.KeySet) { k["master"] = coreapi.Key{Encrypted: k["master"].Encrypted[:123]} },
	} {
		t.Run(name, func(t *testing.T) {
			_, f := splitFixture(t)
			keys := maps.Clone(base)
			edit(keys)
			before := maps.Clone(f)
			if err := f.PutKeys(keys); err == nil || strings.Contains(err.Error(), "UNPRINTABLE") || !reflect.DeepEqual(f, before) {
				t.Fatal("unsafe or partial edit")
			}
			for id, key := range keys {
				f["nested/"+id+".yaml"] = keyDoc(t, id, key)
			}
			reject(t, f)
			if got, err := f.Keys(); err == nil || got != nil || strings.Contains(err.Error(), "UNPRINTABLE") {
				t.Fatal("invalid Key exposed sensitive data")
			}
		})
	}
	_, f := splitFixture(t)
	if err := f.PutKeys(base); err != nil {
		t.Fatal(err)
	}
	doc := keyDoc(t, "master", base["master"])
	for _, bad := range [][]byte{doc, bytes.Replace(doc, []byte("kind: Key"), []byte("kind: Keyring"), 1)} {
		f["other.yaml"] = bad
		reject(t, f)
	}
	delete(f, "other.yaml")
	data := f[KeysFile]
	for _, field := range []string{`publicKey: ""`, "privateKey: UNPRINTABLE", "encrypted: UNPRINTABLE"} {
		invalid := bytes.Replace(doc, []byte("spec:\n"), []byte("spec:\n  "+field+"\n"), 1)
		f[KeysFile] = bytes.Replace(data, doc, invalid, 1)
		reject(t, f)
	}
}
