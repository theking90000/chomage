package profile

import (
	"bytes"
	"io"
	"testing"

	"filippo.io/age"

	"github.com/theking90000/chomage/configuration/intent"
)

func TestRecipientBoundaries(t *testing.T) {

	t.Setenv("CHOMAGE_PASSPHRASE", "synthetic local test passphrase")
	c := intent.Config{Cluster: intent.Cluster{Name: "example", Talos: "v1.14.8", Kubernetes: "v1.37.1", Flux: "v2.10.2"},
		GitOps: &intent.GitOps{Repository: "ssh://git@github.com/synthetic/example.git", Branch: "main", SyncNamespace: intent.DefaultSync, WorkloadNamespace: intent.DefaultWorkloads}}
	s, ring, err := New(t.Context(), c, InitialKeys{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	files, err := intent.Split(c)
	if err != nil {
		t.Fatal(err)
	}
	if err = files.PutKeys(ring); err != nil {
		t.Fatal(err)
	}
	peer, err := s.NewWireKey("peer")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = files.Declare("Network", "private", intent.Network{Subnet: "10.68.0.0/24"}); err != nil {
		t.Fatal(err)
	}
	member := intent.NetworkMember{Network: "private", Key: "peer", Address: "10.68.0.42"}
	if _, err = files.Declare("NetworkMember", "laptop", member, peer); err != nil {
		t.Fatal(err)
	}
	registry := intent.Registry{Repository: "ghcr.io/example/chomage", Credential: "example-pull"}
	if err = s.AddRegistryCredential(files, "packages", registry, "example", []byte("synthetic-token")); err != nil {
		t.Fatal(err)
	}
	if path, err := files.Lookup("Key", "example-pull"); err != nil || path != "packages.yaml" {
		t.Fatal("expected credential in new registry file", path, err)
	}
	c.Registry = "packages"
	cluster, _ := files.Lookup("Cluster", c.Cluster.Name)
	files[cluster], err = intent.Encode(intent.NewResource("Cluster", c.Cluster.Name, c.ClusterResource()))
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := files.Draft()
	if err != nil || resolved.Charts != "oci://ghcr.io/example/chomage/charts" || resolved.ClusterResource() != c.ClusterResource() {
		t.Fatal("registry resolution or round trip", err)
	}
	if err = s.CheckProposal(files, resolved); err != nil {
		t.Fatal(err)
	}
	keys, err := files.Keys()
	if err != nil {
		t.Fatal(err)
	}
	for name, key := range keys {
		cipher, err := key.Ciphertext()
		if err != nil {
			t.Fatal(err)
		}
		// Exercise the underlying age identities directly, independent of CLI policy.
		for _, id := range []*age.X25519Identity{s.master, s.operator} {
			r, e := age.Decrypt(bytes.NewReader(cipher), id)
			want := id == s.master && name != "master" || name == "git-reader" || name == "git-writer" || name == "peer" || name == registry.Credential
			if (e == nil) != want {
				t.Fatalf("incorrect recipient for Key %s", name)
			}
			if e == nil {
				raw, e := io.ReadAll(r)
				if e != nil || len(raw) == 0 || name == "peer" && len(raw) != 32 {
					t.Fatalf("invalid key payload %s", name)
				}
				if name == registry.Credential {
					if !validLogin(resolved, name, raw) {
						t.Fatal("cannot read registry credential")
					}
					other := resolved
					other.Registries = map[string]intent.Registry{"packages": {Repository: "foreign.example/chomage", Credential: name}}
					if validLogin(other, name, raw) {
						t.Fatal("credential usable for a different host")
					}
				}
				clear(raw)
			}
		}
	}
	if _, err = files.Declare("NetworkMember", "duplicate", member); err == nil {
		t.Fatal("duplicate external peer accepted")
	}
	path, err := files.Lookup("Key", "peer")
	if err != nil || path != "laptop.yaml" {
		t.Fatal("expected external peer and key together", path, err)
	}
	files[path], _, _ = bytes.Cut(files[path], []byte("---\n"))
	if _, err = files.Draft(); err == nil {
		t.Fatal("missing referenced WireGuard key accepted")
	}
}
