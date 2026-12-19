package profile

import (
	"bytes"
	"io"
	"os/exec"
	"testing"

	"filippo.io/age"
	"github.com/theking90000/chomage/configuration/intent"
)

func TestRecipientBoundaries(t *testing.T) {
	if _, err := exec.LookPath("talosctl"); err != nil {
		t.Skip("requires local talosctl")
	}
	t.Setenv("CHOMAGE_PASSPHRASE", "synthetic local test passphrase")
	c := intent.Config{Cluster: intent.Cluster{Name: "example", Talos: "v1.14.8", Kubernetes: "v1.37.1", Flux: "v2.10.2"},
		GitOps: &intent.GitOps{Repository: "ssh://git@github.com/synthetic/example.git", Branch: "main", SyncNamespace: intent.DefaultSync, WorkloadNamespace: intent.DefaultWorkloads}}
	s, ring, err := New(t.Context(), c, InitialKeys{Dashboard: true})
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
	if err = s.AddWireKey(files, "peer"); err != nil {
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
			want := id == s.master && name != "master" || name == "dashboard" || name == "peer"
			if (e == nil) != want {
				t.Fatalf("incorrect recipient for Key %s", name)
			}
			if e == nil {
				raw, e := io.ReadAll(r)
				if e != nil || len(raw) == 0 || name == "peer" && len(raw) != 32 {
					t.Fatalf("invalid key payload %s", name)
				}
				clear(raw)
			}
		}
	}
	if _, err = files.Declare("Network", "private", intent.Network{Subnet: "10.68.0.0/24"}); err != nil {
		t.Fatal(err)
	}
	member := intent.NetworkMember{Network: "private", Key: "peer", Address: "10.68.0.42"}
	if _, err = files.Declare("NetworkMember", "laptop", member); err != nil {
		t.Fatal(err)
	}
	if _, err = files.Declare("NetworkMember", "duplicate", member); err == nil {
		t.Fatal("duplicate external peer accepted")
	}
	path, _ := files.Lookup("Key", "peer")
	delete(files, path)
	if _, err = files.Draft(); err == nil {
		t.Fatal("missing referenced WireGuard key accepted")
	}
}
