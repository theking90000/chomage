package profile

import (
	"bytes"
	"filippo.io/age"
	"io"
	"maps"
	"reflect"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/api"
	"github.com/theking90000/chomage/distribution"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
)

func TestRecipientBoundaries(t *testing.T) {

	t.Setenv("CHOMAGE_PASSPHRASE", "synthetic local test passphrase")
	c := instance.Config{Cluster: instance.Cluster{Name: "example", Talos: "v1.14.8", Kubernetes: "v1.37.1", Flux: "v2.10.2"},
		GitOps: &coreapi.GitOps{Repository: "ssh://git@github.com/synthetic/example.git", Branch: "main"}}
	s, ring, err := New(t.Context(), c, InitialKeys{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	t.Run("opaque", func(t *testing.T) { checkOpaqueKey(t, s) })
	// A checkout may retain the encrypted writer after changing distribution.
	// Only the editor requires a usable key. Never substitute the CLI publisher.
	stored := maps.Clone(ring)
	stored["git-writer"] = ring["git-bootstrap"]
	other, err := unlock(c, stored, s.master)
	if distribution.Includes("editor") {
		if err == nil {
			other.Close()
			t.Fatal("accepted bootstrap key in place of editor key")
		}
	} else {
		if err != nil {
			t.Fatal(err)
		}
		defer other.Close()
		if _, ok := ring["git-writer"]; ok || other.files["git-writer"] != nil ||
			other.GitPublicKeys()["git-writer"] != "" || other.ring["git-writer"] != ring["git-bootstrap"] {
			t.Fatal("generated, exposed or changed the inactive writer")
		}
	}
	files, err := instance.Split(c)
	if err != nil {
		t.Fatal(err)
	}
	if err = instance.PutKeys(files, ring); err != nil {
		t.Fatal(err)
	}
	peer, err := s.NewWireKey("peer")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = instance.Declare(files, "Network", "private", networkingapi.Network{Subnet: "10.68.0.0/24"}); err != nil {
		t.Fatal(err)
	}
	member := networkingapi.NetworkMember{Network: "private", Key: "peer", Address: "10.68.0.42"}
	if _, err = instance.Declare(files, "NetworkMember", "laptop", member, peer); err != nil {
		t.Fatal(err)
	}
	registry := coreapi.Registry{Repository: "ghcr.io/example/chomage", Credential: "example-pull"}
	if err = s.AddRegistryCredential(files, "packages", registry, "example", []byte("synthetic-token")); err != nil {
		t.Fatal(err)
	}
	if path, err := instance.Lookup(files, "Key", "example-pull"); err != nil || path != "packages.yaml" {
		t.Fatal("expected credential in new registry file", path, err)
	}
	resolved, err := instance.Draft(files)
	if err != nil || !reflect.DeepEqual(resolved.Registries["packages"], registry) || resolved.ClusterResource() != c.ClusterResource() {
		t.Fatal("registry resolution or round trip", err)
	}
	if err = s.CheckProposal(files, resolved, nil); err != nil {
		t.Fatal(err)
	}
	keys, err := instance.Keys(files)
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
			want := id == s.master && name != "master" || name == "git-reader" || name == "peer" || name == registry.Credential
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
					other.Registries = map[string]coreapi.Registry{"packages": {Repository: "foreign.example/chomage", Credential: name}}
					if validLogin(other, name, raw) {
						t.Fatal("credential usable for a different host")
					}
				}
				clear(raw)
			}
		}
	}
	if _, err = instance.Declare(files, "NetworkMember", "duplicate", member); err == nil {
		t.Fatal("duplicate external peer accepted")
	}
	path, err := instance.Lookup(files, "Key", "peer")
	if err != nil || path != "laptop.yaml" {
		t.Fatal("expected external peer and key together", path, err)
	}
	files[path], _, _ = bytes.Cut(files[path], []byte("---\n"))
	if _, err = instance.Draft(files); err == nil {
		t.Fatal("missing referenced WireGuard key accepted")
	}
}
