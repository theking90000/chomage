package profile

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"filippo.io/age"
	"filippo.io/age/armor"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/networking"
	"github.com/theking90000/chomage/integrations/recovery"
	"golang.org/x/crypto/ssh"
)

var roleKeys = map[string]string{"machine": "ssh", "flux": "flux", "publisher": "git-writer", "dashboard": "dashboard-writer"}

// Rebuild every displayed key from its authenticated role. Do not copy
// arbitrary data, key options, comments or filenames into a public field.
func publicInfo(files map[string][]byte) (map[string]string, error) {
	id, err := age.ParseX25519Identity(strings.TrimSpace(string(files["sops.agekey"])))
	if err != nil {
		return nil, errors.New("invalid SOPS identity")
	}
	k := map[string]string{"sops": id.Recipient().String()}
	for role, key := range roleKeys {
		if files[key] == nil {
			continue
		}
		pub, _, _, _, e := ssh.ParseAuthorizedKey(files[key+".pub"])
		if e != nil || pub.Type() != ssh.KeyAlgoED25519 || !matchSSH(files[key], files[key+".pub"]) {
			return nil, errors.New("invalid SSH key pair")
		}
		k[role] = strings.TrimSuffix(string(ssh.MarshalAuthorizedKey(pub)), "\n")
	}
	if k["machine"] == "" {
		return nil, errors.New("missing machine identity")
	}
	if data := files[tunnelFile]; data != nil {
		var peers map[string][]byte
		err := json.Unmarshal(data, &peers)
		defer wipe(peers)
		if err != nil {
			return nil, errTunnel
		}
		for name, key := range peers {
			public, e := networking.PublicKey(key)
			if e != nil {
				return nil, errTunnel
			}
			k["wireguard-"+name] = public
		}
	}
	return k, nil
}

func armored(cipher []byte) (string, error) {
	var buf bytes.Buffer
	writer := armor.NewWriter(&buf)
	if _, e := writer.Write(cipher); e != nil {
		return "", e
	}
	if e := writer.Close(); e != nil {
		return "", e
	}
	return buf.String(), nil
}

func ciphertexts(keys intent.KeySet) (map[string][]byte, error) {
	out := make(map[string][]byte, len(keys))
	for role, key := range keys {
		b, err := key.Ciphertext()
		if err != nil {
			return nil, err
		}
		out[role] = b
	}
	return out, nil
}

// Verify every visible key, including operator and guest WireGuard keys,
// against the corresponding identity authenticated by the recovery Key.
func openKeys(name string, keys intent.KeySet, identity age.Identity) (map[string][]byte, *recovery.Vault, error) {
	data, err := ciphertexts(keys)
	if err != nil {
		return nil, nil, err
	}
	files, vault, err := recovery.OpenKeys(name, data, identity)
	if err != nil {
		return nil, nil, err
	}
	pub, err := publicInfo(files)
	if err == nil {
		for role, key := range keys {
			if pub[role] != key.PublicKey {
				err = errors.New("public key does not match the encrypted identity")
				break
			}
			delete(pub, role)
		}
	}
	if err != nil || len(pub) != 0 {
		wipe(files)
		return nil, nil, errors.New("public keys differ from the encrypted identities")
	}
	return files, vault, nil
}

// Seal and reopen before any private data can leave the process.
func sealed(c intent.Config, k *lockbox, files map[string][]byte) (intent.KeySet, error) {
	if e := validateCustody(c, files); e != nil {
		return nil, e
	}
	if c.Cluster.Trust == (intent.Trust{}) && files["talosconfig"] != nil {
		if e := archivedAccess(c, files); e != nil {
			return nil, e
		}
	} else if e := validateClients(c, files); e != nil {
		return nil, e
	}
	if e := separate(*k, files); e != nil {
		return nil, e
	}
	public, err := publicInfo(files)
	if err != nil {
		return nil, err
	}
	cipher, err := k.vault.SealKeys(c.Cluster.Name, files, k.recipient)
	if err != nil {
		return nil, err
	}
	keys := make(intent.KeySet, len(cipher))
	for role, body := range cipher {
		encoded, e := armored(body)
		if e != nil {
			return nil, e
		}
		keys[role] = intent.Key{PublicKey: public[role], Encrypted: encoded}
	}
	opened, vault, err := openKeys(c.Cluster.Name, keys, k.identity)
	defer wipe(opened)
	if err != nil || !maps.EqualFunc(opened, files, bytes.Equal) {
		return nil, errors.New("encrypted keys failed their recovery check")
	}
	k.vault = vault
	return keys, nil
}

func readKeys(root string) (intent.KeySet, error) {
	docs, err := intent.ReadFiles(root)
	if err != nil {
		return nil, err
	}
	return docs.Keys()
}

// Offline adoption only adds keys next to recovery or rewraps that key.
// The caller publishes new desired credentials separately after review.
func persist(root string, c intent.Config, k lockbox, files map[string][]byte) error {
	keys, e := sealed(c, &k, files)
	if e != nil {
		return e
	}
	docs, e := intent.ReadFiles(root)
	if e != nil {
		return e
	}
	oldPath, e := docs.Lookup("Key", "recovery")
	if e != nil {
		return e
	}
	before := maps.Clone(docs)
	if e = docs.PutKeys(keys); e != nil {
		return e
	}
	path, e := docs.Lookup("Key", "recovery")
	if e != nil || path == "" {
		return errors.New("cannot establish recovery Key path")
	}
	if _, e = docs.Draft(); e != nil {
		return e
	}
	for p, b := range docs {
		if p != path && !bytes.Equal(b, before[p]) {
			return errors.New("adoption cannot replace an existing identity")
		}
	}
	previous := before[path]
	full := filepath.Join(root, path)
	if oldPath == "" {
		return exclusive(full, docs[path])
	}
	directory := filepath.Dir(full)
	df, err := os.OpenFile(directory, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0)
	if err != nil {
		return errors.New("invalid Key resource parent")
	}
	defer df.Close()
	f, err := os.CreateTemp(directory, ".sealed-")
	if err != nil {
		return errors.New("cannot write encrypted resource")
	}
	defer os.Remove(f.Name())
	n, werr := f.Write(docs[path])
	serr, cerr := f.Sync(), f.Close()
	if n != len(docs[path]) || errors.Join(werr, serr, cerr) != nil {
		return errors.New("incomplete encrypted write, preserving previous Key resource")
	}
	current, e := read(full, intent.MaxResourceFile, false)
	if e != nil || !bytes.Equal(current, previous) {
		return errors.New("Key resource changed before write")
	}
	if os.Rename(f.Name(), full) != nil || df.Sync() != nil {
		return errors.New("cannot confirm publishing the encrypted Key resource")
	}
	return nil
}
