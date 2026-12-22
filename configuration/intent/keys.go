package intent

import (
	"bytes"
	"encoding/base64"
	"errors"
	"maps"
	"slices"

	"filippo.io/age"
)

// Key contains a single binary age file encoded for a YAML scalar.
type Key struct {
	Type      string `yaml:"type"`
	Encrypted string `yaml:"encrypted"`
}
type KeySet map[string]Key

var errKey = errors.New("expected a Key type and base64-encoded age ciphertext")

func (k Key) Ciphertext() ([]byte, error) {
	if len(k.Encrypted) > MaxResourceFile {
		return nil, errKey
	}
	b, err := base64.StdEncoding.Strict().DecodeString(k.Encrypted)
	if err != nil || len(b) > 4<<20 || base64.StdEncoding.EncodeToString(b) != k.Encrypted {
		return nil, errKey
	}
	h, err := age.ExtractHeader(bytes.NewReader(b))
	if err != nil || len(b) <= len(h)+32 || !bytes.HasPrefix(b, h) {
		return nil, errKey
	}
	return b, nil
}

func (keys KeySet) validate() error {
	if len(keys) == 0 {
		return nil
	}
	if len(keys) > MaxFiles || keys["master"].Type != "age" || keys["operator"].Type != "age" || keys["machine"].Type != "ssh" {
		return errors.New("Key resources require master and operator age identities and a machine SSH key")
	}
	total := 0
	for name, k := range keys {
		total += len(k.Encrypted)
		if !Name(name) || total > MaxBundle {
			return errKey
		}
		switch k.Type {
		case "age":
			if name != "master" && name != "operator" {
				return errKey
			}
		case "registry", "ssh", "known-hosts", "wireguard", "talos":
		default:
			return errKey
		}
		if _, err := k.Ciphertext(); err != nil {
			return err
		}
	}
	return nil
}

func (r location) isKey() bool {
	return r.doc.ID().GroupKind() == (GroupKind{CoreGroup, "Key"})
}

func keysIn(rr []location) (KeySet, error) {
	var keys KeySet
	for _, r := range rr {
		if !r.isKey() {
			continue
		}
		var key Key
		if content(r, &key) != nil || len(r.doc.Spec.Content) != 4 {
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
// new ones follow the master key, and a failed edit leaves all files unchanged.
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
	if len(rr)-len(current)+len(keys) > MaxFiles {
		return errors.New("too many YAML resources")
	}
	dst := KeysFile
	changed := map[string]*bytes.Buffer{}
	for _, r := range rr {
		if !r.isKey() {
			continue
		}
		name := r.doc.Metadata.Name
		if name == "master" {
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
		if !r.isKey() || keys[name] == current[name] {
			out.Write(raw[r.start:r.end])
		} else {
			fresh, err := Encode(NewResource("Key", name, keys[name]))
			if err != nil {
				return err
			}
			out.Write(r.withMarker(raw, fresh))
		}
		if r.isKey() && r.file == dst {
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
