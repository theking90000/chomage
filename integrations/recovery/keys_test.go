package recovery

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"maps"
	"testing"

	"filippo.io/age"
)

func TestKeySetAuthentication(t *testing.T) {
	r, id := keyPair(t)
	files := testFiles()
	files["talosconfig"] = []byte("client")
	first, err := (*Vault)(nil).SealKeys("instance", files, r)
	must(t, err)
	opened, vault, err := OpenKeys("instance", first, id)
	must(t, err)
	if !maps.EqualFunc(files, opened, bytes.Equal) {
		t.Fatal("failed to restore key set")
	}
	if data, err := vault.SealKeys("other", opened, r); err == nil || data != nil {
		t.Fatal("vault crossed instance boundary")
	}
	opened["talosconfig"] = []byte("renewed")
	next, err := vault.SealKeys("instance", opened, r)
	must(t, err)
	if !bytes.Equal(first["sops"], next["sops"]) || bytes.Equal(first["talos-client"], next["talos-client"]) || bytes.Equal(first["recovery"], next["recovery"]) {
		t.Fatal("incorrect credential rotation")
	}
	for label, edit := range map[string]func(map[string][]byte){
		"omit":         func(m map[string][]byte) { delete(m, "sops") },
		"addition":     func(m map[string][]byte) { m["unknown"] = m["sops"] },
		"swap":         func(m map[string][]byte) { m["sops"], m["talos-client"] = m["talos-client"], m["sops"] },
		"mix":          func(m map[string][]byte) { m["talos-client"] = first["talos-client"] },
		"replay index": func(m map[string][]byte) { m["recovery"] = first["recovery"] },
	} {
		t.Run(label, func(t *testing.T) {
			changed := maps.Clone(next)
			edit(changed)
			mustRefuse(t, "instance", changed, id)
		})
	}
	// Neither callers' inputs nor returned bytes may alias the cache.
	first["sops"][0] ^= 1
	next["sops"][0] ^= 2
	retry, err := vault.SealKeys("instance", opened, r)
	must(t, err)
	_, _, err = OpenKeys("instance", retry, id)
	must(t, err)
}

func TestOldRecoveryIndexCannotUnlockNewOrRotatedKeys(t *testing.T) {
	before, old := keyPair(t)
	after, current := keyPair(t)
	files := testFiles()
	files["talos-secrets.yaml"] = []byte(partExport)
	initial, err := (*Vault)(nil).SealKeys("lab", files, before)
	must(t, err)
	opened, vault, err := OpenKeys("lab", initial, old)
	must(t, err)
	rewrapped, err := vault.SealKeys("lab", opened, after)
	must(t, err)
	mustRefuse(t, "lab", rewrapped, old)
	opened, next, err := OpenKeys("lab", rewrapped, current)
	must(t, err)
	opened["talos-secrets.yaml"] = bytes.Replace(opened["talos-secrets.yaml"], []byte("talosKey"), []byte("newKey"), 1)
	opened["talosconfig"] = []byte("new-client")
	changed, err := next.SealKeys("lab", opened, after)
	must(t, err)
	got, _, err := OpenKeys("lab", changed, current)
	must(t, err)
	if !maps.EqualFunc(got, opened, bytes.Equal) {
		t.Fatal("failed to recover the new credentials")
	}

	// Simulate full access to the prior index, including its private wrapping keys.
	seen := map[string]bool{}
	for role, entry := range vault.cache {
		public := entry.identity.Recipient().String()
		if seen[public] {
			t.Fatal("two original identities share a wrapping key")
		}
		seen[public] = true
		if role != "talos-ca" && !bytes.Equal(initial[role], changed[role]) {
			t.Fatal("an unchanged credential was resealed")
		}
		for _, name := range []string{"talos-ca", "talos-client"} {
			if data, err := decrypt(changed[name], entry.identity); err == nil || data != nil {
				t.Fatal("an earlier snapshot could decrypt a new credential")
			}
		}
	}
}

func TestRejectMalformedAuthenticatedKeys(t *testing.T) {
	r, id := keyPair(t)
	original, err := (*Vault)(nil).SealKeys("lab", testFiles(), r)
	must(t, err)
	raw, err := decrypt(original[recoveryKey], id)
	must(t, err)
	defer clear(raw)
	for _, variant := range []string{
		"malformed identity", "wrong identity", "shared identity", "unknown role", "reserved role",
		"path", "missing authority", "multiple recipients", "truncated stream",
	} {
		t.Run(variant, func(t *testing.T) {
			sealed := maps.Clone(original)
			var m index
			must(t, json.Unmarshal(raw, &m))
			defer m.wipe()
			entry := m.Keys["sops"]
			switch variant {
			case "malformed identity":
				entry.Identity[0] ^= 1
			case "wrong identity":
				key, err := age.GenerateX25519Identity()
				must(t, err)
				m.Keys["sops"] = wrappedKey{Identity: []byte(key.String()), Digest: entry.Digest}
			case "shared identity":
				key, err := age.ParseX25519Identity(string(entry.Identity))
				must(t, err)
				sealed["talos-client"] = encryptRaw(t, []byte("client"), key.Recipient())
				digest := sha256.Sum256(sealed["talos-client"])
				m.Keys["talos-client"] = wrappedKey{Identity: entry.Identity, Digest: digest[:]}
			case "unknown role", "reserved role", "path":
				role := map[string]string{"unknown role": "install", "reserved role": "trust", "path": "../ssh"}[variant]
				sealed[role], m.Keys[role] = sealed["sops"], entry
				delete(sealed, "sops")
				delete(m.Keys, "sops")
			case "missing authority":
				m.Trust = json.RawMessage(`{"known_hosts":"YQ=="}`)
			case "multiple recipients", "truncated stream":
				body := sealed["sops"]
				if variant == "multiple recipients" {
					key, err := age.ParseX25519Identity(string(entry.Identity))
					must(t, err)
					other, err := age.GenerateX25519Identity()
					must(t, err)
					body = encryptRaw(t, []byte(sentinel), key.Recipient(), other.Recipient())
				} else {
					body = body[:len(body)-1]
				}
				digest := sha256.Sum256(body)
				copy(entry.Digest, digest[:])
				sealed["sops"] = body
			}
			modified, err := json.Marshal(m)
			must(t, err)
			defer clear(modified)
			sealed[recoveryKey] = encryptRaw(t, modified, r)
			mustRefuse(t, "lab", sealed, id)
		})
	}
}
