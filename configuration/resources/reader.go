package resources

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/theking90000/chomage/configuration/catalog"
)

// Reader parses streams against the base catalog. Callers may provide extra
// checks on the original YAML and choose a parent for new declarations.
type Reader struct {
	Catalog      *catalog.Catalog
	ValidateYAML func(catalog.GroupKind, []string, *yaml.Node) error
	Parent       func(ResourceID, []byte) (ResourceID, error)
}

type Metadata struct {
	Name string `yaml:"name" json:"name"`
}

type Resource[T any] struct {
	APIVersion string   `yaml:"apiVersion" json:"apiVersion"`
	Kind       string   `yaml:"kind" json:"kind"`
	Metadata   Metadata `yaml:"metadata" json:"metadata"`
	Spec       T        `yaml:"spec" json:"spec"`
}

type Document = Resource[yaml.Node]

// ResourceID identifies a declaration independently of file layout and API version.
type ResourceID struct {
	Group string `json:"group"`
	Kind  string `json:"kind"`
	Name  string `json:"name"`
}

func (id ResourceID) GroupKind() catalog.GroupKind {
	return catalog.GroupKind{Group: id.Group, Kind: id.Kind}
}

func (r Resource[T]) ID() ResourceID {
	group, _, _ := strings.Cut(r.APIVersion, "/")
	return ResourceID{group, r.Kind, r.Metadata.Name}
}

func Encode(v any) ([]byte, error) {
	var b bytes.Buffer
	e := yaml.NewEncoder(&b)
	e.SetIndent(2)
	if e.Encode(v) != nil || e.Close() != nil {
		return nil, errors.New("cannot encode YAML resource")
	}
	return b.Bytes(), nil
}

// Location records the exact source range and parsed declaration.
type Location struct {
	File       string
	Index      int
	Doc        Document
	root       *yaml.Node
	Start, End int // Byte offsets in file, including the opening document marker.
}

func (r Location) HasSpecField(name string) bool {
	for i := 0; i < len(r.Doc.Spec.Content); i += 2 {
		if r.Doc.Spec.Content[i].Value == name {
			return true
		}
	}
	return false
}

// Decode strictly decodes the spec without echoing invalid data.
func (r Location) Decode(out any) error {
	data, e := Encode(&r.Doc.Spec)
	if e != nil {
		return e
	}
	d := yaml.NewDecoder(bytes.NewReader(data))
	d.KnownFields(true)
	if err := d.Decode(out); err != nil {
		return fmt.Errorf("%s document %d, %w", r.File, r.Index+1, BadYAML(err))
	}
	return nil
}

// Parse reads every document before exposing a lookup result. A repeated identity
// is an error, even if the second copy is identical or in the same file.
func (reader Reader) Parse(f Files) ([]Location, error) {
	if reader.Catalog == nil {
		return nil, errors.New("missing resource catalog")
	}
	if len(f) == 0 || len(f) > MaxFiles {
		return nil, errors.New("invalid number of YAML files")
	}
	total := 0
	seen := map[ResourceID]bool{}
	var result []Location
	for _, path := range f.Names() {
		b := f[path]
		total += len(b)
		if !ResourcePath(path) || len(b) == 0 || len(b) > MaxResourceFile || total > MaxBundle {
			return nil, errors.New("invalid YAML resource path or size")
		}
		dec := yaml.NewDecoder(bytes.NewReader(b))
		line, offset := 1, 0
		for i := 0; ; i++ {
			var node yaml.Node
			err := dec.Decode(&node)
			if err == io.EOF {
				if i == 0 {
					return nil, fmt.Errorf("%s has no YAML document", path)
				}
				break
			}
			if err != nil {
				return nil, fmt.Errorf("%s, %w", path, BadYAML(err))
			}
			if len(result) >= MaxFiles || len(node.Content) != 1 || node.Content[0].Kind != yaml.MappingNode {
				return nil, fmt.Errorf("%s, expected one resource per YAML document", path)
			}
			var doc Document
			if node.Decode(&doc) != nil || doc.APIVersion == "" || len(validation.IsDNS1035Label(doc.Metadata.Name)) != 0 || doc.Spec.Kind != yaml.MappingNode ||
				len(node.Content[0].Content) != 8 {
				return nil, fmt.Errorf("%s document %d, expected apiVersion, kind, metadata.name and spec", path, i+1)
			}
			for j, key := range node.Content[0].Content {
				if j%2 == 0 && key.Value == "metadata" && len(node.Content[0].Content[j+1].Content) != 2 {
					return nil, fmt.Errorf("%s, metadata only accepts name", path)
				}
			}
			id := doc.ID()
			checks := reader
			want := reader.Catalog.Lookup(id.GroupKind()).APIVersion()
			if want != doc.APIVersion && catalog.ExternalGroup(id.Group) {
				_, version, _ := strings.Cut(doc.APIVersion, "/")
				if len(validation.IsDNS1035Label(version)) != 0 || len(validation.IsDNS1035Label(strings.ToLower(id.Kind))) != 0 {
					return nil, fmt.Errorf("%s document %d, invalid external apiVersion or kind", path, i+1)
				}
				// Check the stream structure without applying a different
				// version's field types or validation rules.
				checks = Reader{}
			} else if want != doc.APIVersion {
				if want == "" {
					want = reader.Catalog.UniqueKind(id.Kind).APIVersion()
				}
				if want == "" {
					return nil, fmt.Errorf("%s document %d, unknown resource kind", path, i+1)
				}
				return nil, fmt.Errorf("%s document %d, %s requires apiVersion %s", path, i+1, id.Kind, want)
			}
			if err := checks.checkTree(id.GroupKind(), &node); err != nil {
				return nil, fmt.Errorf("%s, %w", path, err)
			}
			if seen[id] {
				return nil, fmt.Errorf("duplicate %s/%s named %s", id.Group, id.Kind, id.Name)
			}
			seen[id] = true
			// YAML reports the opening line. Advance once across the stream
			// so batch edits preserve every neighboring document byte-for-byte.
			for ; line < node.Line; line++ {
				next := bytes.IndexByte(b[offset:], '\n')
				if next < 0 {
					return nil, errors.New("cannot locate YAML document")
				}
				offset += next + 1
			}
			if i > 0 {
				result[len(result)-1].End = offset
			}
			result = append(result, Location{File: path, Index: i, Doc: doc, root: &node, Start: offset, End: len(b)})
		}
	}
	return result, nil
}

// Specs returns the authored specs at the exact versions available in selected.
// Nil includes pending versions. Callers must authorize access separately.
func (reader Reader) Specs(f Files, selected *catalog.Catalog) (map[ResourceID]yaml.Node, error) {
	rr, err := reader.Parse(f)
	if err != nil {
		return nil, err
	}
	out := make(map[ResourceID]yaml.Node, len(rr))
	for _, r := range rr {
		id := r.Doc.ID()
		if selected == nil || selected.Lookup(id.GroupKind()).APIVersion() == r.Doc.APIVersion {
			out[id] = r.Doc.Spec
		}
	}
	return out, nil
}

func (reader Reader) Lookup(f Files, id ResourceID) (string, error) {
	rr, err := reader.Parse(f)
	if err != nil {
		return "", err
	}
	for _, r := range rr {
		if r.Doc.ID() == id {
			return r.File, nil
		}
	}
	return "", nil
}

var errorLine = regexp.MustCompile(`line ([0-9]+)`)

// BadYAML exposes only the line number because a document may contain secrets.
func BadYAML(err error) error {
	msg := "invalid YAML, unknown field, duplicate key or incorrect type"
	if m := errorLine.FindStringSubmatch(err.Error()); len(m) == 2 {
		return fmt.Errorf("line %s, %s", m[1], msg)
	}
	return errors.New(msg)
}

func (reader Reader) checkTree(kind catalog.GroupKind, node *yaml.Node, path ...string) error {
	if node == nil || len(path) > 32 {
		return errors.New("configuration nesting exceeds the limit")
	}
	if node.Anchor != "" || node.Alias != nil || node.Style&yaml.TaggedStyle != 0 || node.Tag == "!!merge" || node.Tag == "!!null" {
		return fmt.Errorf("line %d, null values, anchors, aliases, merges and tags are forbidden", node.Line)
	}
	if reader.Catalog != nil && node.Kind == yaml.ScalarNode && len(path) > 1 && path[0] == "spec" {
		typ, format := reader.Catalog.FieldType(kind, path[1:])
		if typ == "boolean" {
			if node.Tag != "!!bool" || (node.Value != "true" && node.Value != "false") {
				return fmt.Errorf("line %d, %s requires unquoted true or false", node.Line, strings.Join(path, "."))
			}
			return nil
		}
		// Typed int64 fields never pass through the float64 chart values decoder.
		if typ == "integer" && format == "int64" && node.Tag != "!!str" {
			if node.Tag != "!!int" || !json.Valid([]byte(node.Value)) {
				return fmt.Errorf("line %d, expected a decimal integer", node.Line)
			}
			return nil
		}
	}
	if reader.ValidateYAML != nil {
		if err := reader.ValidateYAML(kind, path, node); err != nil {
			return err
		}
	}
	if node.Kind == yaml.ScalarNode && !validScalar(node, path) {
		return fmt.Errorf("line %d, quote ambiguous strings and use lossless decimal numbers", node.Line)
	}
	for i, c := range node.Content {
		sub := path
		switch node.Kind {
		case yaml.MappingNode:
			if i%2 == 0 {
				if c.Tag != "!!str" {
					return fmt.Errorf("line %d, expected a string key", c.Line)
				}
			} else {
				sub = append(path, node.Content[i-1].Value)
			}
		case yaml.SequenceNode:
			sub = append(path, "")
		}
		if err := reader.checkTree(kind, c, sub...); err != nil {
			return err
		}
	}
	return nil
}

// YAML 1.1 readers can turn plain strings into booleans or sexagesimal
// numbers. Quoting preserves their meaning through Kustomize and Helm.
var ambiguousString = regexp.MustCompile(`^(?:[yYnN]|yes|Yes|YES|no|No|NO|on|On|ON|off|Off|OFF|[-+]?[1-9][0-9_]*(?::[0-5]?[0-9])+(?:[.][0-9_]*)?)$`)

// Inspect the original tags before yaml.v3 can coerce a boolean into a
// string identity. checkTree handles the explicitly boolean fields first.
func validScalar(n *yaml.Node, path []string) bool {
	if n.Tag == "!!str" {
		return n.Style != 0 || !ambiguousString.MatchString(n.Value)
	}
	if len(path) < 2 || path[0] != "spec" {
		return false
	}
	return n.Tag == "!!bool" && (n.Value == "true" || n.Value == "false") ||
		(n.Tag == "!!int" || n.Tag == "!!float") && losslessNumber(n.Value)
}

// The JSON patch step uses float64. Reject non-decimal YAML forms and
// numbers whose decimal value would silently change during the round trip.
func losslessNumber(raw string) bool {
	if len(raw) > 128 || !json.Valid([]byte(raw)) {
		return false
	}
	f, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.Abs(f) >= 1<<53 {
		return false
	}
	if f == 0 {
		// Avoid expanding an unbounded negative exponent after underflow.
		mantissa, _, _ := strings.Cut(strings.ToLower(raw), "e")
		return !strings.ContainsAny(mantissa, "123456789")
	}
	exact, ok := new(big.Rat).SetString(raw)
	rendered, _ := new(big.Rat).SetString(strconv.FormatFloat(f, 'g', -1, 64))
	return ok && exact.Cmp(rendered) == 0
}
