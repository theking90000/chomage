package intent

import (
	"bytes"
	"errors"
	"maps"
	"slices"

	"github.com/theking90000/chomage/applications/core/api"
)

func validateKeys(keys coreapi.KeySet) error {
	if len(keys) > MaxFiles {
		return errors.New("too many YAML resources")
	}
	total := 0
	for _, key := range keys {
		total += len(key.Encrypted)
		if total > MaxBundle {
			return coreapi.ErrKey
		}
	}
	return keys.Validate()
}

func (r location) isKey() bool {
	return r.doc.ID().GroupKind() == (GroupKind{CoreGroup, "Key"})
}

func keysIn(rr []location) (coreapi.KeySet, error) {
	var keys coreapi.KeySet
	for _, r := range rr {
		if !r.isKey() {
			continue
		}
		var key coreapi.Key
		if content(r, &key) != nil || len(r.doc.Spec.Content) != 4 {
			return nil, coreapi.ErrKey
		}
		if keys == nil {
			keys = coreapi.KeySet{}
		}
		keys[r.doc.Metadata.Name] = key
	}
	if err := validateKeys(keys); err != nil {
		return nil, err
	}
	return keys, nil
}

// Keys returns nil when the instance contains no encrypted identities.
func (f Files) Keys() (coreapi.KeySet, error) {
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
func (f Files) PutKeys(keys coreapi.KeySet) error {
	if f == nil {
		return errors.New("missing output files")
	}
	if err := validateKeys(keys); err != nil {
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
