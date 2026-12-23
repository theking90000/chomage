package profile

import (
	"bytes"
	"crypto/rand"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
)

func checkOpaqueKey(t *testing.T, s *Session) {
	const name = "opaque-example"
	input := make([]byte, MaxOpaqueBytes)
	rand.Read(input)
	defer clear(input)
	input[0], input[1], input[len(input)-1] = 0, 0xff, '\n'
	for _, invalid := range [][]byte{nil, make([]byte, MaxOpaqueBytes+1)} {
		if _, err := s.SealOpaque(name, invalid); err == nil {
			t.Fatal("accepted out-of-bounds input")
		}
	}
	key, err := s.SealOpaque(name, input)
	if err != nil {
		t.Fatal(err)
	}
	ring := maps.Clone(s.ring)
	ring[name] = key
	t.Run("delivery", func(t *testing.T) { checkDelivery(t, s, key, input) })
	recovered, err := unlock(*s.desired, ring, s.master)
	if err != nil {
		t.Fatal(err)
	}
	defer recovered.Close()
	got, err := recovered.openOpaque(name)
	defer clear(got)
	if err != nil || !bytes.Equal(got, input) || len(recovered.files) != len(s.files) {
		t.Fatal("binary credential lost or projected at unlock")
	}
	if data, err := decrypt(key, s.operator, 1); err == nil || len(data) != 0 {
		t.Fatal("operator could decrypt master-only Key")
	}
	if same, err := recovered.SealOpaque(name, input); err != nil || same != key {
		t.Fatal("unchanged bytes produced a new ciphertext")
	}

	// No protected role, even one encrypted for master alone, may be
	// exposed by copying its ciphertext into an opaque declaration.
	for role, original := range s.ring {
		ring[name] = coreapi.Key{Type: "opaque", Encrypted: original.Encrypted}
		if data, err := recovered.openOpaque(name); err == nil || data != nil {
			t.Fatalf("released relabeled %s credential", role)
		}
	}
	ring[name] = key
	ring["opaque-copy"] = key
	if data, err := recovered.openOpaque("opaque-copy"); err == nil || data != nil {
		t.Fatal("released bytes under another name")
	}
	delete(ring, "opaque-copy")
	other := *s.desired
	other.Cluster.Name = "other"
	recovered.desired = &other
	if data, err := recovered.openOpaque(name); err == nil || data != nil {
		t.Fatal("released credential for another cluster")
	}
	recovered.desired = s.desired
	for _, role := range []string{"master", "machine", "git-writer", "recovery-wireguard", "talos-ca"} {
		if _, err := recovered.SealOpaque(role, input); err == nil {
			t.Fatalf("accepted reserved name %s", role)
		}
	}

	raw := append(s.opaqueHeader(name), input...)
	defer clear(raw)
	wrapped := func(data []byte, recipients ...age.Recipient) coreapi.Key {
		k, err := seal("opaque", data, recipients...)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	for reason, bad := range map[string]coreapi.Key{
		"truncated":       {Type: "opaque", Encrypted: key.Encrypted[:len(key.Encrypted)-4]},
		"wrong recipient": wrapped(raw, s.operator.Recipient()),
		"extra recipient": wrapped(raw, s.master.Recipient(), s.operator.Recipient()),
		"empty":           wrapped(s.opaqueHeader(name), s.master.Recipient()),
		"oversized":       wrapped(append(s.opaqueHeader(name), make([]byte, MaxOpaqueBytes+1)...), s.master.Recipient()),
	} {
		ring[name] = bad
		if check, err := unlock(*s.desired, ring, s.master); err == nil || check != nil {
			t.Fatalf("recovery accepted %s opaque Key", reason)
		}
	}
}

func checkDelivery(t *testing.T, s *Session, key coreapi.Key, expected []byte) {
	const name = "opaque-example"
	c := *s.desired
	c.Registries = map[string]coreapi.Registry{"packages": {Repository: "registry.example.org/product"}}
	app := coreapi.Application{Namespace: "isolated", Package: coreapi.Package{Registry: "packages", Name: "charts/example"}, Version: "1.0.0", Digest: "sha256:" + strings.Repeat("a", 64)}
	c.Applications = map[string]coreapi.Application{"example": app}
	files, err := instance.Split(c)
	if err != nil {
		t.Fatal(err)
	}
	ring := maps.Clone(s.ring)
	key.DeliverTo = "example"
	ring[name] = key
	root := t.TempDir()
	write := func() {
		t.Helper()
		if err := instance.PutKeys(files, ring); err != nil {
			t.Fatal(err)
		}
		for path, data := range files {
			if err := os.WriteFile(filepath.Join(root, path), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	write()
	c, err = instance.Draft(files)
	if err != nil {
		t.Fatal(err)
	}
	recovered, err := unlock(c, ring, s.master)
	if err != nil {
		t.Fatal(err)
	}
	defer recovered.Close()
	claim := c.KeyDeliveries[name]
	var projected []byte
	if err := recovered.ProjectOpaque(root, name, claim, func(data []byte) error {
		if !bytes.Equal(data, expected) {
			t.Fatal("wrong bytes")
		}
		projected = data
		return nil
	}); err != nil || len(projected) == 0 || !bytes.Equal(projected, make([]byte, len(projected))) {
		t.Fatal("projection or cleanup", err)
	}
	deny := func(who string, request coreapi.KeyDelivery) {
		t.Helper()
		if recovered.ProjectOpaque(root, who, request, func([]byte) error { t.Fatal("released unauthorized bytes"); return nil }) == nil {
			t.Fatal("accepted changed authority")
		}
	}
	deny("git-bootstrap", claim)
	deny(name, coreapi.KeyDelivery{Application: "other", Revision: claim.Revision})
	deny(name, coreapi.KeyDelivery{Application: "example", Revision: app.Digest})
	rotated, err := recovered.SealOpaque(name, expected[:5])
	if err != nil || rotated.DeliverTo != claim.Application || rotated.Encrypted == key.Encrypted {
		t.Fatal("lost recipient on rotation", err)
	}
	ring = maps.Clone(ring)
	ring[name] = rotated
	write()
	deny(name, claim)
	if _, err := ring.Deliveries(nil); err == nil {
		t.Fatal("missing recipient")
	}
	app.Namespace = ""
	if _, err := ring.Deliveries(map[string]coreapi.Application{"example": app}); err == nil {
		t.Fatal("shared recipient")
	}
}
