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

// Only the recovery Key is password-protected. Its encrypted contents bind
// the instance, its trust pins and the exact set of named age ciphertexts.
// The wrapping identity never becomes a workload or an operator credential.
type index struct {
	Version  string
	Instance string
	Identity []byte
	Trust    []byte
	Digests  map[string][]byte
}

// Vault is the result of authenticating the complete set. Reuse an envelope
// only if its name and plaintext still match. No digest of plaintext enters Git.
type Vault struct {
	instance string
	identity *age.X25519Identity
	cache    map[string]cachedKey
}

type cachedKey struct {
	digest     [sha256.Size]byte
	ciphertext []byte
}

func (v *Vault) SealKeys(name string, files map[string][]byte, recipient age.Recipient) (map[string][]byte, error) {
	if !instanceName.MatchString(name) || !validFiles(files) || !supportedRecipient(recipient) {
		return nil, errSeal
	}
	parts, err := splitKeys(files)
	if err != nil {
		return nil, errFiles
	}
	defer clearKeyParts(parts)
	if len(parts) < 2 || len(parts) > maxKeys || len(parts["trust"]) == 0 || parts[recoveryKey] != nil {
		return nil, errFiles
	}
	if v == nil {
		id, e := age.GenerateX25519Identity()
		if e != nil {
			return nil, errSeal
		}
		v = &Vault{instance: name, identity: id}
	}
	if v.instance != name || v.identity == nil {
		return nil, errSeal
	}
	meta := index{Version: indexVersion, Instance: name, Identity: []byte(v.identity.String()), Trust: parts["trust"], Digests: map[string][]byte{}}
	defer clear(meta.Identity)
	out := make(map[string][]byte, len(parts))
	for role, plain := range parts {
		if role == "trust" {
			continue
		}
		if !instanceName.MatchString(role) {
			return nil, errFiles
		}
		if old, ok := v.cache[role]; ok && sha256.Sum256(plain) == old.digest {
			out[role] = bytes.Clone(old.ciphertext)
		} else {
			out[role], err = encrypt(plain, v.identity.Recipient())
			if err != nil {
				return nil, errSeal
			}
		}
		digest := sha256.Sum256(out[role])
		meta.Digests[role] = digest[:]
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
	raw, err := decrypt(sealed[recoveryKey], identity)
	if err != nil {
		return nil, nil, errOpen
	}
	defer clear(raw)
	var meta index
	err = json.Unmarshal(raw, &meta)
	defer clear(meta.Identity)
	defer clear(meta.Trust)
	if err != nil || meta.Version != indexVersion || meta.Instance != name || len(meta.Trust) == 0 || len(meta.Digests) != len(sealed)-1 {
		return nil, nil, errOpen
	}
	encoded, err := json.Marshal(meta)
	defer clear(encoded)
	if err != nil || !bytes.Equal(encoded, raw) {
		return nil, nil, errOpen
	}
	left := 2 * MaxCiphertext
	for role, want := range meta.Digests {
		body := sealed[role]
		if !instanceName.MatchString(role) || role == recoveryKey || role == "trust" || len(body) == 0 || len(body) > MaxCiphertext || len(body) > left {
			return nil, nil, errOpen
		}
		left -= len(body)
		digest := sha256.Sum256(body)
		if !bytes.Equal(want, digest[:]) {
			return nil, nil, errOpen
		}
	}
	key, err := age.ParseX25519Identity(string(meta.Identity))
	if err != nil {
		return nil, nil, errOpen
	}
	v := &Vault{instance: name, identity: key, cache: make(map[string]cachedKey, len(meta.Digests))}
	parts := map[string][]byte{"trust": meta.Trust}
	defer clearKeyParts(parts)
	for role := range meta.Digests {
		plain, e := decrypt(sealed[role], key)
		if e != nil {
			return nil, nil, errOpen
		}
		parts[role] = plain
		v.cache[role] = cachedKey{digest: sha256.Sum256(plain), ciphertext: bytes.Clone(sealed[role])}
	}
	files, err := joinKeys(parts)
	if err != nil || !validFiles(files) {
		clearKeyParts(files)
		return nil, nil, errOpen
	}
	return files, v, nil
}
