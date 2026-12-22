package resources

import (
	"bytes"
	"errors"
	"fmt"
	"slices"

	"go.yaml.in/yaml/v3"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/theking90000/chomage/configuration/catalog"
)

// StageSpecs rewrites only the selected documents. A nil spec deletes a
// document. Like StageDeclaration, this operates on a private candidate and
// leaves reference validation to the caller once all edits are staged.
func (reader Reader) StageSpecs(f Files, changes map[ResourceID]*yaml.Node) error {
	rr, err := reader.Parse(f)
	if err != nil {
		return err
	}
	// Start at the end so earlier source offsets remain valid.
	for _, r := range slices.Backward(rr) {
		spec, ok := changes[r.Doc.ID()]
		if !ok {
			continue
		}
		raw := f[r.File]
		start := r.Start
		if r.Index == 0 {
			// Leading comments are attached to the parsed document.
			start = 0
		}
		var replacement []byte
		if spec != nil {
			fields := r.root.Content[0].Content
			for i := 0; i < len(fields); i += 2 {
				if fields[i].Value == "spec" {
					fields[i+1] = spec
					break
				}
			}
			fresh, err := Encode(r.root)
			if err != nil {
				return err
			}
			replacement = r.WithMarker(raw, fresh)
		}
		if spec == nil && start == 0 && r.End == len(raw) {
			delete(f, r.File)
		} else {
			f[r.File] = slices.Concat(raw[:start], replacement, raw[r.End:])
		}
	}
	return nil
}

// StageDeclaration resolves the version from the selected catalog. It appends
// the declaration and any related documents to the parent stream when possible.
func (reader Reader) StageDeclaration(f Files, selected *catalog.Catalog, id ResourceID, spec any, related ...any) (string, error) {
	if f == nil || len(validation.IsDNS1035Label(id.Name)) != 0 {
		return "", errors.New("expected a short DNS label for the resource name")
	}
	if selected == nil || reader.Catalog == nil {
		return "", errors.New("missing resource catalog")
	}
	version := selected.Lookup(id.GroupKind()).APIVersion()
	if version == "" {
		return "", errors.New("unknown resource group or kind")
	}
	doc, err := Encode(Resource[any]{version, id.Kind, Metadata{Name: id.Name}, spec})
	if err != nil {
		return "", err
	}
	var parent ResourceID
	if reader.Parent != nil {
		parent, err = reader.Parent(id, doc)
		if err != nil {
			return "", err
		}
	}
	var path string
	// A transaction can remove the last document before staging a new one.
	if len(f) > 0 {
		rr, err := reader.Parse(f)
		if err != nil {
			return "", err
		}
		for _, r := range rr {
			if r.Doc.ID() == id {
				return "", fmt.Errorf("%s %s already exists", id.Kind, id.Name)
			}
		}
		if r, err := find(rr, parent); err != nil {
			return "", err
		} else if r != nil {
			path = r.File
		}
	}
	for _, item := range related {
		fresh, err := Encode(item)
		if err != nil {
			return "", err
		}
		doc = slices.Concat(doc, DocumentSeparator(doc), fresh)
	}
	if len(doc) > MaxResourceFile {
		return "", errors.New("updated YAML exceeds the file limit")
	}
	separator := DocumentSeparator(f[path])
	if path != "" && len(f[path])+len(separator)+len(doc) <= MaxResourceFile {
		doc = slices.Concat(f[path], separator, doc)
	} else {
		path = f.UnusedPath(id.Name)
	}
	f[path] = doc
	return path, nil
}

// An omitted name selects the only declaration of a group and kind.
func find(rr []Location, id ResourceID) (*Location, error) {
	var match *Location
	for i := range rr {
		candidate := rr[i].Doc.ID()
		if candidate.GroupKind() != id.GroupKind() || id.Name != "" && candidate.Name != id.Name {
			continue
		}
		if match != nil {
			return nil, fmt.Errorf("ambiguous %s reference", id.Kind)
		}
		match = &rr[i]
	}
	return match, nil
}

func DocumentSeparator(stream []byte) []byte {
	if bytes.HasSuffix(stream, []byte("\n")) {
		return []byte("---\n")
	}
	return []byte("\n---\n")
}

// InsertSpecField adds one reference without reformatting the stream.
func (reader Reader) InsertSpecField(f Files, id ResourceID, key, value string) error {
	rr, err := reader.Parse(f)
	if err != nil {
		return err
	}
	r, err := find(rr, id)
	if err != nil {
		return err
	}
	if r == nil {
		return fmt.Errorf("missing %s", id.Kind)
	}
	if r.HasSpecField(key) {
		return fmt.Errorf("%s.spec.%s already exists, review it before adding a reference", id.Kind, key)
	}
	spec := r.Doc.Spec
	b := f[r.File]
	lines := bytes.SplitAfterN(b, []byte("\n"), spec.Line)
	offset := len(b) - len(lines[len(lines)-1])
	encoded, err := Encode(value)
	if err != nil {
		return err
	}
	field := append([]byte(key+": "), encoded...)
	if spec.Style&yaml.FlowStyle != 0 {
		offset += len(string([]rune(string(b[offset:]))[:spec.Column]))
		field = append(bytes.TrimSpace(field), ',', ' ')
	} else {
		field = append(bytes.Repeat([]byte(" "), spec.Column-1), field...)
	}
	f[r.File] = slices.Concat(b[:offset], field, b[offset:])
	return nil
}

// Put edits one resource by identity, keeping its current path and any
// neighboring documents. The default destination is used only on creation.
func (reader Reader) Put(f Files, id ResourceID, preferred string, spec any) error {
	if reader.Catalog == nil {
		return errors.New("missing resource catalog")
	}
	version := reader.Catalog.Lookup(id.GroupKind()).APIVersion()
	if version == "" {
		return errors.New("unknown resource kind")
	}
	if len(validation.IsDNS1035Label(id.Name)) != 0 {
		return errors.New("expected a short DNS label for the resource name")
	}
	rr, err := reader.Parse(f)
	if err != nil {
		return err
	}
	path := preferred
	existing, err := find(rr, id)
	if err != nil {
		return err
	}
	if existing != nil {
		if version != existing.Doc.APIVersion {
			return errors.New("cannot change the resource version")
		}
		path = existing.File
	}
	if !ResourcePath(path) {
		return errors.New("invalid output path")
	}
	fresh, err := Encode(Resource[any]{version, id.Kind, Metadata{Name: id.Name}, spec})
	if err != nil {
		return err
	}
	out := fresh
	if existing != nil {
		out = slices.Concat(f[path][:existing.Start], existing.WithMarker(f[path], fresh), f[path][existing.End:])
	} else if len(f[path]) != 0 {
		return errors.New("new resource would overwrite an existing file")
	}
	if len(out) > MaxResourceFile {
		return errors.New("updated YAML exceeds the file limit")
	}
	f[path] = out
	return nil
}

func (r Location) WithMarker(b, fresh []byte) []byte {
	if bytes.HasPrefix(b[r.Start:], []byte("---")) {
		return append([]byte("---\n"), fresh...)
	}
	return fresh
}
