package recovery

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"

	"filippo.io/age"
)

const (
	indexVersion = "chomage/keys/v1"
	recoveryKey  = "recovery"
	maxKeys      = 300 // one per node plus platform identities for up to 256 nodes
)

// Only the recovery Key uses the master secret. Its encrypted contents bind
// the instance, its trust pins and the exact set of named age ciphertexts.
type index struct {
	Version  string
	Instance string
	Trust    json.RawMessage // a canonical JSON byte map from splitKeys
	Keys     map[string]wrappedKey
}

type wrappedKey struct {
	Identity []byte
	Digest   []byte
}

func (m index) wipe() {
	clear(m.Trust)
	for _, key := range m.Keys {
		clear(key.Identity)
	}
}

// Vault caches an authenticated snapshot for resealing. Keep it private.
// No digest of plaintext enters Git.
type Vault struct {
	instance string
	cache    map[string]cachedKey
}

type cachedKey struct {
	identity   *age.X25519Identity
	digest     [sha256.Size]byte
	ciphertext []byte
}

// SealKeys creates a snapshot, reusing ciphertext only for unchanged roles.
// A nil Vault starts from scratch. Each new or changed part gets a fresh
// wrapping identity so earlier snapshots cannot decrypt its replacement.
func (v *Vault) SealKeys(name string, files map[string][]byte, recipient age.Recipient) (map[string][]byte, error) {
	if !instanceName.MatchString(name) || !supportedRecipient(recipient) || v != nil && v.instance != name {
		return nil, errSeal
	}
	parts, err := splitKeys(files)
	defer clearKeyParts(parts)
	if err != nil || len(parts) < 2 || len(parts) > maxKeys || len(files["authority.json"]) == 0 {
		return nil, errFiles
	}
	if v == nil {
		v = &Vault{}
	}
	meta := index{Version: indexVersion, Instance: name, Trust: parts["trust"], Keys: map[string]wrappedKey{}}
	defer meta.wipe()
	out := make(map[string][]byte, len(parts))
	for role, plain := range parts {
		if role == "trust" {
			continue
		}
		if !instanceName.MatchString(role) || role == recoveryKey {
			return nil, errFiles
		}
		old, ok := v.cache[role]
		key := old.identity
		if ok && sha256.Sum256(plain) == old.digest {
			out[role] = bytes.Clone(old.ciphertext)
		} else {
			key, err = age.GenerateX25519Identity()
			if err != nil {
				return nil, errSeal
			}
			out[role], err = encrypt(plain, key.Recipient())
			if err != nil {
				return nil, errSeal
			}
		}
		digest := sha256.Sum256(out[role])
		meta.Keys[role] = wrappedKey{Identity: []byte(key.String()), Digest: digest[:]}
	}
	raw, err := json.Marshal(meta)
	defer clear(raw)
	if err != nil {
		return nil, errSeal
	}
	out[recoveryKey], err = encrypt(raw, recipient)
	if err != nil {
		return nil, errSeal
	}
	return out, nil
}

// OpenKeys performs the password KDF once. Check all names and ciphertexts
// before decrypting any client credential. Never expose a partial result.
func OpenKeys(name string, sealed map[string][]byte, identity age.Identity) (map[string][]byte, *Vault, error) {
	if !instanceName.MatchString(name) || len(sealed) < 2 || len(sealed) > maxKeys {
		return nil, nil, errOpen
	}
	left := 2 * MaxCiphertext
	for role, body := range sealed {
		if !instanceName.MatchString(role) || role == "trust" || len(body) == 0 || len(body) > MaxCiphertext || len(body) > left {
			return nil, nil, errOpen
		}
		left -= len(body)
	}
	raw, err := decrypt(sealed[recoveryKey], identity)
	if err != nil {
		return nil, nil, errOpen
	}
	defer clear(raw)
	var meta index
	err = json.Unmarshal(raw, &meta)
	defer meta.wipe()
	if err != nil || meta.Version != indexVersion || meta.Instance != name || len(meta.Trust) == 0 || len(meta.Keys) != len(sealed)-1 {
		return nil, nil, errOpen
	}
	// Reject duplicate names, unknown fields, aliases and trailing bytes.
	encoded, err := json.Marshal(meta)
	defer clear(encoded)
	if err != nil || !bytes.Equal(encoded, raw) {
		return nil, nil, errOpen
	}
	for role, entry := range meta.Keys {
		body, ok := sealed[role]
		digest := sha256.Sum256(body)
		if !ok || role == recoveryKey || !bytes.Equal(entry.Digest, digest[:]) {
			return nil, nil, errOpen
		}
	}
	v := &Vault{instance: name, cache: make(map[string]cachedKey, len(meta.Keys))}
	parts := map[string][]byte{"trust": meta.Trust}
	defer clearKeyParts(parts)
	seen := make(map[string]bool, len(meta.Keys))
	for role, entry := range meta.Keys {
		key, err := age.ParseX25519Identity(string(entry.Identity))
		if err != nil {
			return nil, nil, errOpen
		}
		// Never carry a shared wrapping key forward into a later snapshot.
		public := key.Recipient().String()
		if seen[public] {
			return nil, nil, errOpen
		}
		seen[public] = true
		plain, err := decrypt(sealed[role], key)
		if err != nil {
			return nil, nil, errOpen
		}
		parts[role] = plain
		v.cache[role] = cachedKey{identity: key, digest: sha256.Sum256(plain), ciphertext: bytes.Clone(sealed[role])}
	}
	files, err := joinKeys(parts)
	if err != nil || len(files["authority.json"]) == 0 {
		clearKeyParts(files)
		return nil, nil, errOpen
	}
	return files, v, nil
}
