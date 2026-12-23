package profile

import (
	"bytes"
	"crypto/rand"
	"maps"
	"testing"

	"filippo.io/age"

	"github.com/theking90000/chomage/applications/core/api"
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
