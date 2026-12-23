// Package declarations handles encrypted Key documents in instance YAML streams.
package declarations

import (
	"bytes"
	"errors"
	"maps"
	"slices"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/configuration/resources"
)

const KeysFile = "keys.yaml"

func validateKeys(keys coreapi.KeySet) error {
	if len(keys) > resources.MaxFiles {
		return errors.New("too many YAML resources")
	}
	total := 0
	for _, key := range keys {
		total += len(key.Encrypted)
		if total > resources.MaxBundle {
			return coreapi.ErrKey
		}
	}
	return keys.Validate()
}

func IsKey(r resources.Location) bool {
	return r.Doc.ID().GroupKind() == (catalog.GroupKind{Group: coreapi.Group, Kind: "Key"})
}

func KeysIn(rr []resources.Location) (coreapi.KeySet, error) {
	var keys coreapi.KeySet
	for _, r := range rr {
		if !IsKey(r) {
			continue
		}
		var key coreapi.Key
		if r.Decode(&key) != nil {
			return nil, coreapi.ErrKey
		}
		fields := 2
		if key.DeliverTo != "" {
			fields++
		}
		if len(r.Doc.Spec.Content) != 2*fields {
			return nil, coreapi.ErrKey
		}
		if keys == nil {
			keys = coreapi.KeySet{}
		}
		keys[r.Doc.Metadata.Name] = key
	}
	if err := validateKeys(keys); err != nil {
		return nil, err
	}
	return keys, nil
}

// Keys returns nil when the instance contains no encrypted identities.
func Keys(reader resources.Reader, f resources.Files) (coreapi.KeySet, error) {
	if len(f) == 0 {
		return nil, nil
	}
	rr, err := reader.Parse(f)
	if err != nil {
		return nil, err
	}
	return KeysIn(rr)
}

// PutKeys requires the complete desired set. Existing keys stay in place,
// new ones follow the master key, and a failed edit leaves all files unchanged.
func PutKeys(reader resources.Reader, f resources.Files, keys coreapi.KeySet) error {
	if f == nil {
		return errors.New("missing output files")
	}
	if err := validateKeys(keys); err != nil {
		return err
	}
	var rr []resources.Location
	if len(f) != 0 {
		var err error
		rr, err = reader.Parse(f)
		if err != nil {
			return err
		}
	}
	current, err := KeysIn(rr)
	if err != nil {
		return err
	}
	if len(rr)-len(current)+len(keys) > resources.MaxFiles {
		return errors.New("too many YAML resources")
	}
	dst := KeysFile
	changed := map[string]*bytes.Buffer{}
	for _, r := range rr {
		if !IsKey(r) {
			continue
		}
		name := r.Doc.Metadata.Name
		if name == "master" {
			dst = r.File
		}
		if _, ok := keys[name]; !ok {
			return errors.New("cannot omit an existing Key")
		}
		if current[name] != keys[name] && changed[r.File] == nil {
			changed[r.File] = new(bytes.Buffer)
		}
	}
	if len(keys) > len(current) {
		changed[dst] = new(bytes.Buffer)
	}
	if len(changed) == 0 {
		return nil
	}
	version := reader.Catalog.Lookup(catalog.GroupKind{Group: coreapi.Group, Kind: "Key"}).APIVersion()
	encodeKey := func(name string) ([]byte, error) {
		return resources.Encode(resources.Resource[coreapi.Key]{
			APIVersion: version, Kind: "Key",
			Metadata: resources.Metadata{Name: name}, Spec: keys[name],
		})
	}
	insertAt := 0
	for _, r := range rr {
		out := changed[r.File]
		if out == nil {
			continue
		}
		raw := f[r.File]
		if r.Index == 0 {
			out.Write(raw[:r.Start])
		}
		name := r.Doc.Metadata.Name
		if !IsKey(r) || keys[name] == current[name] {
			out.Write(raw[r.Start:r.End])
		} else {
			fresh, err := encodeKey(name)
			if err != nil {
				return err
			}
			out.Write(r.WithMarker(raw, fresh))
		}
		if IsKey(r) && r.File == dst {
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
		fresh, err := encodeKey(name)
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
	if _, err := reader.Parse(next); err != nil {
		return err
	}
	maps.Copy(f, next)
	return nil
}
