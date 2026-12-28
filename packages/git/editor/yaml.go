package editor

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"
)

// Accept JSON object values, including typed Go slices and numbers, without
// passing caller-owned values or arbitrary Go types to the YAML encoder.
func jsonObject(fields map[string]any) (map[string]any, error) {
	b, err := json.Marshal(fields)
	var obj map[string]any
	if err != nil || yaml.Load(b, &obj) != nil || obj == nil {
		return nil, errors.New("expected a JSON object")
	}
	return obj, nil
}

func encode(id ID, spec map[string]any) ([]byte, error) {
	fields, err := jsonObject(spec)
	if err != nil {
		return nil, err
	}
	decl := struct {
		APIVersion string `yaml:"apiVersion"`
		Kind       string
		Metadata   map[string]string
		Spec       map[string]any
	}{id.APIVersion, id.Kind, map[string]string{"name": id.Name}, fields}
	data, err := yaml.Dump(decl, yaml.WithLineWidth(-1))
	if err != nil {
		return nil, errors.New("cannot encode declaration")
	}
	return data, nil
}

func sameDeclaration(a, b []byte) bool {
	var left, right map[string]any
	return yaml.Load(a, &left) == nil && yaml.Load(b, &right) == nil && reflect.DeepEqual(left, right)
}

func (s *Session) index(f *file) error {
	var nodes []yaml.Node
	if !utf8.Valid(f.original) || yaml.Load(f.original, &nodes, yaml.WithAllDocuments()) != nil {
		return errors.New("invalid YAML stream")
	}
	// YAML reports the line of each opening marker. Split the original
	// stream at those boundaries, retaining leading comments on the first.
	line, offset := 1, 0
	for i, n := range nodes {
		start := offset
		if i+1 == len(nodes) {
			offset = len(f.original)
		} else {
			for ; line < nodes[i+1].Line; line++ {
				end := bytes.IndexByte(f.original[offset:], '\n')
				if end < 0 {
					return errors.New("cannot locate YAML document")
				}
				offset += end + 1
			}
			if !bytes.HasPrefix(f.original[offset:], []byte("---")) {
				return errors.New("cannot locate YAML document marker")
			}
		}
		raw := f.original[start:offset]
		doc := &document{original: raw, current: raw}
		f.docs = append(f.docs, doc)
		if root := n.Content[0]; root.Tag == "!!null" && root.Value == "" {
			continue
		}
		id, ok := identity(&n)
		if !ok {
			return fmt.Errorf("document %d: invalid declaration", i+1)
		}
		if s.resources[id] != nil {
			return fmt.Errorf("document %d: duplicate resource identity", i+1)
		}
		doc.file = f
		s.resources[id] = doc
	}
	return nil
}

func identity(n *yaml.Node) (ID, bool) {
	var obj map[string]any
	if !plain(n) || n.Load(&obj) != nil {
		return ID{}, false
	}
	r := Resource(obj)
	id := r.ID()
	return id, id.valid() && r.Spec() != nil
}

func (d *document) resource() (Resource, error) {
	var obj map[string]any
	if yaml.Load(d.current, &obj) != nil {
		return nil, errors.New("cannot decode declaration")
	}
	return obj, nil
}

// Aliases and merge keys can make one edit affect other fields. Only accept
// plain declarations whose mappings have unambiguous string keys.
func plain(n *yaml.Node) bool {
	if n.Anchor != "" || n.Alias != nil || n.Style&yaml.TaggedStyle != 0 || n.Tag == "!!merge" {
		return false
	}
	for i, child := range n.Content {
		if n.Kind == yaml.MappingNode && i%2 == 0 && child.Tag != "!!str" {
			return false
		}
		if !plain(child) {
			return false
		}
	}
	return true
}

func (d *document) patched(changes map[string]any) ([]byte, error) {
	fields, err := jsonObject(changes)
	if err != nil {
		return nil, err
	}
	var root, patch yaml.Node
	if yaml.Load(d.current, &root) != nil || patch.Dump(fields, yaml.WithLineWidth(-1)) != nil {
		return nil, errors.New("cannot prepare spec patch")
	}
	decl := root.Content[0]
	spec := decl.Content[keyIndex(decl, "spec")+1]
	if !merge(spec, &patch) {
		return d.current, nil
	}
	// Undoing a change should also undo all formatting changes it caused.
	var want, original map[string]any
	if root.Load(&want) != nil {
		return nil, errors.New("invalid patched declaration")
	}
	if d.original != nil && yaml.Load(d.original, &original) == nil && reflect.DeepEqual(want, original) {
		return d.original, nil
	}
	opts := []yaml.Option{yaml.WithLineWidth(-1)}
	if root.Line < decl.Line || bytes.HasPrefix(d.current, []byte("---")) {
		opts = append(opts, yaml.WithExplicitStart())
	}
	if bytes.Contains(d.current, []byte("\r\n")) {
		opts = append(opts, yaml.WithLineBreak(yaml.LineBreakCRLN))
	}
	data, err := yaml.Dump(&root, opts...)
	var got map[string]any
	if err != nil || yaml.Load(data, &got) != nil || !reflect.DeepEqual(got, want) {
		return nil, errors.New("cannot encode patched declaration without changing values")
	}
	return data, nil
}

func keyIndex(n *yaml.Node, key string) int {
	for i := 0; i < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return i
		}
	}
	return len(n.Content)
}

// Merge into the syntax tree so unchanged fields keep their order and style.
func merge(dst, patch *yaml.Node) bool {
	if patch.Kind != yaml.MappingNode {
		var a, b any
		if dst.Kind != 0 && dst.Load(&a) == nil && patch.Load(&b) == nil && reflect.DeepEqual(a, b) {
			return false
		}
		if dst.Kind == yaml.SequenceNode && patch.Kind == yaml.SequenceNode {
			patch.Style = dst.Style
		}
		if dst.Tag == "!!str" && patch.Tag == "!!str" && dst.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle) != 0 {
			patch.Style = dst.Style
		}
		patch.HeadComment, patch.LineComment, patch.FootComment = dst.HeadComment, dst.LineComment, dst.FootComment
		*dst = *patch
		return true
	}
	changed := dst.Kind != yaml.MappingNode
	if changed {
		dst.Kind, dst.Tag, dst.Style, dst.Value, dst.Content = yaml.MappingNode, "!!map", 0, "", nil
	}
	for i := 0; i < len(patch.Content); i += 2 {
		key, value := patch.Content[i], patch.Content[i+1]
		j := keyIndex(dst, key.Value)
		if value.Tag == "!!null" {
			if j < len(dst.Content) {
				dst.Content = slices.Delete(dst.Content, j, j+2)
				changed = true
			}
			continue
		}
		if j == len(dst.Content) {
			dst.Content = append(dst.Content, key, new(yaml.Node))
			changed = true
		}
		if merge(dst.Content[j+1], value) {
			changed = true
		}
	}
	return changed
}
