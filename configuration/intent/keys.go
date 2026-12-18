package intent

import (
	"bytes"
	"errors"
	"io"
	"maps"
	"slices"
	"strings"

	"filippo.io/age"
	"filippo.io/age/armor"
	"golang.org/x/crypto/ssh"
)

// Each Key protects one identity. The authenticated inventory is checked
// separately during unlock. Public Config never contains these resources.
type Key struct {
	PublicKey string `yaml:"publicKey,omitempty"`
	Encrypted string `yaml:"encrypted"`
}

type KeySet map[string]Key

var errKey = errors.New("invalid Key public information or age ciphertext")

// Ciphertext checks the armor and age envelope without decrypting the key.
func (k Key) Ciphertext() ([]byte, error) {
	const limit = 4 << 20
	if len(k.Encrypted) > MaxResourceFile {
		return nil, errKey
	}
	b, err := io.ReadAll(io.LimitReader(armor.NewReader(strings.NewReader(k.Encrypted)), limit+1))
	if err != nil || len(b) > limit {
		return nil, errKey
	}
	h, err := age.ExtractHeader(bytes.NewReader(b))
	if err != nil || len(b) <= len(h)+32 || !bytes.HasPrefix(b, h) {
		return nil, errKey
	}
	return b, nil
}

func validPublicKey(name, value string) bool {
	if len(value) > 160 {
		return false
	}
	switch name {
	case "machine", "flux", "publisher", "dashboard":
		key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(value))
		return err == nil && key.Type() == ssh.KeyAlgoED25519 && string(ssh.MarshalAuthorizedKey(key)) == value+"\n"
	case "sops":
		recipient, err := age.ParseX25519Recipient(value)
		return err == nil && recipient.String() == value
	}
	if id, ok := strings.CutPrefix(name, "wireguard-"); ok && (id == "operator" || UUID(id)) {
		return TunnelKey(value)
	}
	return value == ""
}

func (keys KeySet) validate() error {
	if len(keys) == 0 {
		return nil
	}
	if len(keys) > maxFiles {
		return errors.New("too many Key resources")
	}
	for _, name := range []string{"recovery", "machine", "sops"} {
		if _, ok := keys[name]; !ok {
			return errors.New("Key resources require recovery, machine and sops")
		}
	}
	seen := map[string]bool{}
	total := 0
	for name, k := range keys {
		total += len(k.Encrypted)
		if !Name(name) || total > maxBundle || !validPublicKey(name, k.PublicKey) {
			return errKey
		}
		if k.PublicKey != "" {
			if seen[k.PublicKey] {
				return errors.New("Key public identities must be distinct")
			}
			seen[k.PublicKey] = true
		}
		if _, err := k.Ciphertext(); err != nil {
			return err
		}
	}
	return nil
}

func keysIn(rr []location) (KeySet, error) {
	var keys KeySet
	for _, r := range rr {
		if r.doc.Kind != "Key" {
			continue
		}
		var key Key
		if content(r, &key) != nil || key.PublicKey == "" && len(r.doc.Spec.Content) != 2 {
			return nil, errKey
		}
		if keys == nil {
			keys = KeySet{}
		}
		keys[r.doc.Metadata.Name] = key
	}
	if err := keys.validate(); err != nil {
		return nil, err
	}
	return keys, nil
}

// Keys returns nil when the instance contains no encrypted identities.
func (f Files) Keys() (KeySet, error) {
	if len(f) == 0 {
		return nil, nil
	}
	rr, err := f.resources()
	if err != nil {
		return nil, err
	}
	return keysIn(rr)
}

// PutKeys requires the complete desired set. Existing keys stay in place,
// new ones follow recovery, and a failed edit leaves all files unchanged.
func (f Files) PutKeys(keys KeySet) error {
	if f == nil {
		return errors.New("missing output files")
	}
	if err := keys.validate(); err != nil {
		return err
	}
	var rr []location
	if len(f) != 0 {
		var err error
		rr, err = f.resources()
		if err != nil {
			return err
		}
	}
	current, err := keysIn(rr)
	if err != nil {
		return err
	}
	if len(rr)-len(current)+len(keys) > maxFiles {
		return errors.New("too many YAML resources")
	}
	dst := KeysFile
	changed := map[string]*bytes.Buffer{}
	for _, r := range rr {
		if r.doc.Kind != "Key" {
			continue
		}
		name := r.doc.Metadata.Name
		if name == "recovery" {
			dst = r.file
		}
		if _, ok := keys[name]; !ok {
			return errors.New("cannot omit an existing Key")
		}
		if current[name] != keys[name] && changed[r.file] == nil {
			changed[r.file] = new(bytes.Buffer)
		}
	}
	if len(keys) > len(current) {
		changed[dst] = new(bytes.Buffer)
	}
	if len(changed) == 0 {
		return nil
	}
	insertAt := 0
	for _, r := range rr {
		out := changed[r.file]
		if out == nil {
			continue
		}
		raw := f[r.file]
		if r.index == 0 {
			out.Write(raw[:r.start])
		}
		name := r.doc.Metadata.Name
		if r.doc.Kind != "Key" || keys[name] == current[name] {
			out.Write(raw[r.start:r.end])
		} else {
			fresh, err := Encode(NewResource("Key", name, keys[name]))
			if err != nil {
				return err
			}
			out.Write(r.withMarker(raw, fresh))
		}
		if r.doc.Kind == "Key" && r.file == dst {
			insertAt = out.Len()
		}
	}
	// Keep new identities with the existing group, even in a mixed stream.
	var suffix []byte
	if len(keys) > len(current) && insertAt > 0 {
		out := changed[dst]
		suffix = bytes.Clone(out.Bytes()[insertAt:])
		out.Truncate(insertAt)
	}
	for _, name := range slices.Sorted(maps.Keys(keys)) {
		if _, exists := current[name]; exists {
			continue
		}
		fresh, err := Encode(NewResource("Key", name, keys[name]))
		if err != nil {
			return err
		}
		out := changed[dst]
		if out.Len() != 0 {
			if !bytes.HasSuffix(out.Bytes(), []byte("\n")) {
				out.WriteByte('\n')
			}
			out.WriteString("---\n")
		}
		out.Write(fresh)
	}
	if len(suffix) != 0 {
		changed[dst].Write(suffix)
	}
	next := maps.Clone(f)
	for path, out := range changed {
		next[path] = out.Bytes()
	}
	if _, err := next.resources(); err != nil {
		return err
	}
	maps.Copy(f, next)
	return nil
}
