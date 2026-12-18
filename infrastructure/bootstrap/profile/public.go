package profile

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/crypto/ssh"
)

// PublicKeys is the closed set of enrollment files allowed beside the archive.
// Only canonical public keys are exported, never a private file or its comment.
func PublicKeys() map[string]string {
	return map[string]string{
		"recovery/machine.pub": "ssh", "recovery/flux.pub": "flux",
		"recovery/git-writer.pub": "git-writer", "recovery/dashboard-writer.pub": "dashboard-writer",
	}
}

func CanonicalPublic(data []byte) bool {
	key, _, opts, rest, e := ssh.ParseAuthorizedKey(data)
	return e == nil && key.Type() == ssh.KeyAlgoED25519 && len(opts) == 0 && len(rest) == 0 &&
		bytes.Equal(data, ssh.MarshalAuthorizedKey(key))
}

// Older archives may predate the public copies. Any copy that is present must
// be identical to its own role's authenticated key. No implicit key rotation.
func enrollment(root string, files map[string][]byte, create bool) error {
	for name, role := range PublicKeys() {
		path := filepath.Join(root, name)
		data := files[role+".pub"]
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			if !create || data == nil {
				continue
			}
			if !CanonicalPublic(data) || exclusive(path, data) != nil {
				return errors.New("cannot publish canonical public key " + name)
			}
		}
		actual, e := read(path, 512, false)
		if e != nil || !CanonicalPublic(actual) || !bytes.Equal(actual, data) {
			return errors.New(name + " does not match the encrypted recovery identity")
		}
	}
	return nil
}
