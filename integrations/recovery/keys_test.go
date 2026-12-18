package recovery

import (
	"bytes"
	"maps"
	"testing"

	"filippo.io/age"
)

func TestKeySetAuthentication(t *testing.T) {
	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{"authority.json": []byte("pins"), "sops.agekey": []byte("example"), "talosconfig": []byte("client")}
	first, err := (*Vault)(nil).SealKeys("instance", files, id.Recipient())
	if err != nil {
		t.Fatal(err)
	}
	opened, vault, err := OpenKeys("instance", first, id)
	if err != nil || !maps.EqualFunc(files, opened, bytes.Equal) {
		t.Fatal("failed to restore key set")
	}
	opened["talosconfig"] = []byte("renewed")
	next, err := vault.SealKeys("instance", opened, id.Recipient())
	if err != nil || !bytes.Equal(first["sops"], next["sops"]) || bytes.Equal(first["talos-client"], next["talos-client"]) || bytes.Equal(first["recovery"], next["recovery"]) {
		t.Fatal("incorrect credential rotation")
	}
	for label, edit := range map[string]func(map[string][]byte){
		"omit":         func(m map[string][]byte) { delete(m, "sops") },
		"addition":     func(m map[string][]byte) { m["unknown"] = m["sops"] },
		"swap":         func(m map[string][]byte) { m["sops"], m["talos-client"] = m["talos-client"], m["sops"] },
		"mix":          func(m map[string][]byte) { m["talos-client"] = first["talos-client"] },
		"replay index": func(m map[string][]byte) { m["recovery"] = first["recovery"] },
	} {
		changed := maps.Clone(next)
		edit(changed)
		if data, unlocked, e := OpenKeys("instance", changed, id); e == nil || data != nil || unlocked != nil {
			t.Fatalf("accepted %s", label)
		}
	}
	if data, unlocked, e := OpenKeys("other", next, id); e == nil || data != nil || unlocked != nil {
		t.Fatal("accepted wrong instance")
	}
}
