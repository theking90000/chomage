package profile

import (
	"bytes"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"filippo.io/age"
	"filippo.io/age/armor"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/recovery"
	"golang.org/x/crypto/ssh"
)

var roleKeys = map[string]string{"machine": "ssh", "flux": "flux", "publisher": "git-writer", "dashboard": "dashboard-writer"}

// Rebuild every displayed key from its authenticated role. Do not copy
// arbitrary data, key options, comments or filenames into a public field.
func publicInfo(files map[string][]byte) (intent.Keyring, error) {
	id, err := age.ParseX25519Identity(strings.TrimSpace(string(files["sops.agekey"])))
	if err != nil {
		return intent.Keyring{}, errors.New("invalid SOPS identity")
	}
	k := intent.Keyring{SOPSRecipient: id.Recipient().String(), PublicKeys: map[string]string{}}
	for role, key := range roleKeys {
		if files[key] == nil {
			continue
		}
		pub, _, _, _, e := ssh.ParseAuthorizedKey(files[key+".pub"])
		if e != nil || pub.Type() != ssh.KeyAlgoED25519 || !matchSSH(files[key], files[key+".pub"]) {
			return intent.Keyring{}, errors.New("invalid SSH key pair")
		}
		k.PublicKeys[role] = strings.TrimSuffix(string(ssh.MarshalAuthorizedKey(pub)), "\n")
	}
	if k.PublicKeys["machine"] == "" {
		return intent.Keyring{}, errors.New("a Keyring needs its machine identity")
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

// Seal and reopen before any private data can leave the process.
func sealed(c intent.Config, k lockbox, files map[string][]byte) (intent.Keyring, error) {
	if e := validate(c, files); e != nil {
		return intent.Keyring{}, e
	}
	if e := separate(k, files); e != nil {
		return intent.Keyring{}, e
	}
	public, err := publicInfo(files)
	if err != nil {
		return intent.Keyring{}, err
	}
	cipher, err := recovery.Seal(c.Cluster.Name, files, k.recipient)
	if err != nil {
		return intent.Keyring{}, err
	}
	public.Encrypted, err = armored(cipher)
	if err != nil {
		return intent.Keyring{}, err
	}
	check, err := public.Ciphertext()
	if err != nil || !bytes.Equal(check, cipher) {
		return intent.Keyring{}, errors.New("age armor did not round-trip")
	}
	opened, err := recovery.Open(c.Cluster.Name, check, k.identity)
	defer wipe(opened)
	if err != nil || !maps.EqualFunc(opened, files, bytes.Equal) {
		return intent.Keyring{}, errors.New("encrypted Keyring self-check failed")
	}
	return public, nil
}

func readKeyring(root, name string) (*intent.Keyring, error) {
	docs, err := intent.ReadFiles(root)
	if err != nil {
		return nil, err
	}
	return docs.Keyring(name)
}

func readCipher(root, name string) ([]byte, error) {
	k, err := readKeyring(root, name)
	if err != nil || k == nil {
		return nil, errors.New("expected the encrypted Keyring resource")
	}
	return k.Ciphertext()
}

// Update the Keyring in its own YAML stream, whether or not it shares that
// file with another resource. No plaintext temporary files are created.
func persist(root string, c intent.Config, k lockbox, files map[string][]byte) error {
	ring, e := sealed(c, k, files)
	if e != nil {
		return e
	}
	docs, e := intent.ReadFiles(root)
	if e != nil {
		return e
	}
	oldPath, e := docs.Lookup("Keyring", c.Cluster.Name)
	if e != nil {
		return e
	}
	previous := docs[oldPath]
	if e = docs.Put("Keyring", c.Cluster.Name, intent.KeysFile, ring); e != nil {
		return e
	}
	path, e := docs.Lookup("Keyring", c.Cluster.Name)
	if e != nil || path == "" {
		return errors.New("cannot establish updated Keyring path")
	}
	if _, e = docs.Draft(); e != nil {
		return e
	}
	full := filepath.Join(root, path)
	if oldPath == "" {
		return exclusive(full, docs[path])
	}
	directory := filepath.Dir(full)
	df, err := os.OpenFile(directory, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0)
	if err != nil {
		return errors.New("invalid Keyring parent")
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
		return errors.New("incomplete encrypted write, preserving previous Keyring")
	}
	current, e := read(full, intent.MaxResourceFile, false)
	if e != nil || !bytes.Equal(current, previous) {
		return errors.New("Keyring changed before write")
	}
	if os.Rename(f.Name(), full) != nil || df.Sync() != nil {
		return errors.New("cannot confirm publishing the encrypted Keyring")
	}
	return nil
}
