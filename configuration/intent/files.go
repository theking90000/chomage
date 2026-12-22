package intent

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/catalog"
)

// These are default *output* names only. Discovery never uses them to infer
// kind or resource identity.
const RootFile = "cluster.yaml"
const KeysFile = "keys.yaml"
const MaxBundle = 12 << 20
const MaxFiles = 512
const MaxResourceFile = 6 << 20

// Files may contain encrypted resources. Only the derived public Config may
// be returned by an unprivileged HTTP endpoint.
type Files map[string][]byte

func (f Files) Names() []string { return slices.Sorted(maps.Keys(f)) }

func ResourcePath(name string) bool {
	if !utf8.ValidString(name) || !fs.ValidPath(name) || !strings.HasSuffix(name, ".yaml") || len(name) > 1024 ||
		strings.ContainsAny(name, "\\:") || strings.IndexFunc(name, unicode.IsControl) >= 0 ||
		strings.EqualFold(filepath.Base(name), "kustomization.yaml") {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if len(part) > 255 || strings.HasPrefix(part, ".") || strings.TrimSpace(part) != part {
			return false
		}
	}
	return true
}

func readFile(root *os.Root, p string) ([]byte, error) {
	info, err := root.Lstat(p)
	if err != nil || !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > MaxResourceFile {
		return nil, errors.New("expected a nonempty regular YAML file of at most 6 MiB")
	}
	f, err := root.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errors.New("cannot open resource")
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) || !actual.Mode().IsRegular() {
		return nil, errors.New("resource changed during discovery")
	}
	b, err := io.ReadAll(io.LimitReader(f, MaxResourceFile+1))
	if err != nil || int64(len(b)) != info.Size() {
		return nil, errors.New("incomplete or changing resource")
	}
	return b, nil
}

// ReadFiles loads YAML streams recursively. Directories, filenames and order
// have no semantic meaning. A file argument explicitly limits an offline read
// to one stream. Live operations always use the complete repository.
func ReadFiles(path string) (Files, error) {
	info, err := os.Lstat(path)
	if err != nil || (!info.IsDir() && !info.Mode().IsRegular()) {
		return nil, errors.New("expected an instance directory or YAML file")
	}
	dir := path
	if !info.IsDir() {
		dir = filepath.Dir(path)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, errors.New("cannot open instance directory")
	}
	defer root.Close()
	f := Files{}
	total := 0
	load := func(name string) error {
		if !ResourcePath(name) {
			return errors.New("use ordinary .yaml files, without hidden paths or Kustomize files")
		}
		if len(f) >= MaxFiles {
			return errors.New("too many YAML files")
		}
		b, err := readFile(root, name)
		if err != nil {
			return fmt.Errorf("%s, %w", name, err)
		}
		total += len(b)
		if total > MaxBundle {
			return errors.New("combined instance exceeds 12 MiB")
		}
		f[name] = b
		return nil
	}
	if !info.IsDir() {
		err = load(filepath.Base(path))
	} else {
		err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return errors.New("cannot read complete instance")
			}
			if name == "." {
				return nil
			}
			if d.IsDir() {
				if strings.HasPrefix(d.Name(), ".") {
					return fs.SkipDir
				}
				return nil
			}
			if strings.EqualFold(d.Name(), "kustomization") || strings.EqualFold(d.Name(), "kustomization.yml") || d.Name() == ".sourceignore" {
				return errors.New("Flux and Kustomize control files belong in the product")
			}
			if strings.HasSuffix(d.Name(), ".yaml") {
				return load(name)
			}
			if strings.HasSuffix(d.Name(), ".yml") {
				return errors.New("use .yaml for every resource")
			}
			return nil
		})
	}
	if err != nil {
		return nil, err
	}
	if len(f) == 0 {
		return nil, errors.New("no YAML resources found")
	}
	return f, nil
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

func NewResource[T any](kind, name string, spec T) Resource[T] {
	return Resource[T]{APIVersion(kind), kind, Metadata{Name: name}, spec}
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

type location struct {
	file       string
	index      int
	doc        Document
	root       *yaml.Node
	start, end int // Byte offsets in file, including the opening document marker.
}

// Parse every document before exposing a lookup result. A repeated identity
// is an error, even if the second copy is identical or in the same file.
func (f Files) resources() ([]location, error) {
	if len(f) == 0 || len(f) > MaxFiles {
		return nil, errors.New("invalid number of YAML files")
	}
	total := 0
	seen := map[ResourceID]bool{}
	var result []location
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
				return nil, fmt.Errorf("%s, %w", path, badYAML(err))
			}
			if len(result) >= MaxFiles || len(node.Content) != 1 || node.Content[0].Kind != yaml.MappingNode {
				return nil, fmt.Errorf("%s, expected one resource per YAML document", path)
			}
			var doc Document
			if node.Decode(&doc) != nil || doc.APIVersion == "" || !coreapi.Name(doc.Metadata.Name) || doc.Spec.Kind != yaml.MappingNode ||
				len(node.Content[0].Content) != 8 {
				return nil, fmt.Errorf("%s document %d, expected apiVersion, kind, metadata.name and spec", path, i+1)
			}
			for j, key := range node.Content[0].Content {
				if j%2 == 0 && key.Value == "metadata" && len(node.Content[0].Content[j+1].Content) != 2 {
					return nil, fmt.Errorf("%s, metadata only accepts name", path)
				}
			}
			id := doc.ID()
			if catalog.ExternalGroup(id.Group) {
				_, version, _ := strings.Cut(doc.APIVersion, "/")
				if len(validation.IsDNS1035Label(version)) != 0 || len(validation.IsDNS1035Label(strings.ToLower(id.Kind))) != 0 {
					return nil, fmt.Errorf("%s document %d, invalid external apiVersion or kind", path, i+1)
				}
			} else if want := id.GroupKind().APIVersion(); want != doc.APIVersion {
				if want == "" {
					want = APIVersion(id.Kind)
				}
				if want == "" {
					return nil, fmt.Errorf("%s document %d, unknown resource kind", path, i+1)
				}
				return nil, fmt.Errorf("%s document %d, %s requires apiVersion %s", path, i+1, id.Kind, want)
			}
			if err := checkTree(id.GroupKind(), &node); err != nil {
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
				result[len(result)-1].end = offset
			}
			result = append(result, location{file: path, index: i, doc: doc, root: &node, start: offset, end: len(b)})
		}
	}
	return result, nil
}

// Specs returns the authored nodes, including protected documents. Callers
// exposing data to others must separately authorize each resource.
func (f Files) Specs() (map[ResourceID]yaml.Node, error) {
	return f.SpecsWithCatalog(nil)
}

// SpecsWithCatalog restricts the result to the exact versions available
// in selected. Nil returns all authored specs, including pending versions.
func (f Files) SpecsWithCatalog(selected *catalog.Catalog) (map[ResourceID]yaml.Node, error) {
	rr, err := f.resources()
	if err != nil {
		return nil, err
	}
	out := make(map[ResourceID]yaml.Node, len(rr))
	for _, r := range rr {
		id := r.doc.ID()
		if selected == nil || selected.Lookup(catalog.GroupKind(id.GroupKind())).APIVersion() == r.doc.APIVersion {
			out[id] = r.doc.Spec
		}
	}
	return out, nil
}

// StageSpecs rewrites only the selected documents. A nil spec deletes a
// document. Like StageDeclaration, this operates on a private candidate and
// leaves reference validation to Draft after all changes have been staged.
func (f Files) StageSpecs(changes map[ResourceID]*yaml.Node) error {
	rr, err := f.resources()
	if err != nil {
		return err
	}
	// Start at the end so earlier source offsets remain valid.
	for _, r := range slices.Backward(rr) {
		spec, ok := changes[r.doc.ID()]
		if !ok {
			continue
		}
		raw := f[r.file]
		start := r.start
		if r.index == 0 {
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
			replacement = r.withMarker(raw, fresh)
		}
		if spec == nil && start == 0 && r.end == len(raw) {
			delete(f, r.file)
		} else {
			f[r.file] = slices.Concat(raw[:start], replacement, raw[r.end:])
		}
	}
	return nil
}

func (f Files) Lookup(kind, name string) (string, error) {
	id := ID(kind, name)
	rr, e := f.resources()
	if e != nil {
		return "", e
	}
	for _, r := range rr {
		if r.doc.ID() == id {
			return r.file, nil
		}
	}
	return "", nil
}

// Declare appends related resources to their parent's stream when possible.
// This only affects new declarations. A rejected draft leaves f untouched.
func (f Files) Declare(kind, name string, spec any, keys ...Resource[coreapi.Key]) (string, error) {
	next := maps.Clone(f)
	path, err := next.StageDeclaration(ID(kind, name), spec, keys...)
	if err != nil {
		return "", err
	}
	if _, err := next.Draft(); err != nil {
		return "", err
	}
	f[path] = next[path]
	return path, nil
}

// StageDeclaration uses the same placement rules for CLI and API requests.
func (f Files) StageDeclaration(id ResourceID, spec any, keys ...Resource[coreapi.Key]) (string, error) {
	return f.StageDeclarationWithCatalog(schemas, id, spec, keys...)
}

// StageDeclarationWithCatalog resolves the version for a new declaration
// from the editor's observed schemas. Existing documents retain their version.
func (f Files) StageDeclarationWithCatalog(selected *catalog.Catalog, id ResourceID, spec any, keys ...Resource[coreapi.Key]) (string, error) {
	kind, name := id.Kind, id.Name
	if f == nil || !coreapi.Name(name) {
		return "", errors.New("expected a short DNS label for the resource name")
	}
	rr, err := f.resources()
	if err != nil {
		return "", err
	}
	if selected == nil {
		return "", errors.New("missing resource catalog")
	}
	version := selected.Lookup(catalog.GroupKind(id.GroupKind())).APIVersion()
	if version == "" {
		return "", errors.New("unknown resource group or kind")
	}
	doc, err := Encode(Resource[any]{version, kind, Metadata{Name: name}, spec})
	if err != nil {
		return "", err
	}
	// Inspect the serialized declaration so typed and untyped callers
	// agree on ownership. This information only affects placement.
	var owner Resource[struct {
		Machine       string   `yaml:"machine"`
		NetworkMember string   `yaml:"networkMember"`
		Application   string   `yaml:"application"`
		Applications  []string `yaml:"applications"`
	}]
	var parent ResourceID
	switch id.GroupKind() {
	case GroupKind{NetworkingGroup, "NetworkMember"}, GroupKind{CoreGroup, "ClusterMember"},
		GroupKind{NetworkingGroup, "ClusterAccess"}, GroupKind{EditorGroup, "Permission"}, GroupKind{UpdaterGroup, "UpdatePolicy"}:
		if yaml.Unmarshal(doc, &owner) != nil {
			return "", errors.New("invalid owner reference")
		}
		switch kind {
		case "ClusterAccess":
			parent = ID("NetworkMember", owner.Spec.NetworkMember)
		case "Permission":
			parent = ID("Application", owner.Spec.Application)
		case "UpdatePolicy":
			if len(owner.Spec.Applications) == 1 {
				parent = ID("Application", owner.Spec.Applications[0])
			}
		default:
			parent = ID("Machine", owner.Spec.Machine)
		}
	}
	var path string
	platform := id == ID("Application", coreapi.PlatformName)
	for _, r := range rr {
		existing := r.doc.ID()
		if existing == id {
			return "", fmt.Errorf("%s %s already exists", kind, name)
		}
		if existing == parent || platform && existing.GroupKind() == (GroupKind{CoreGroup, "Cluster"}) {
			path = r.file
		}
	}
	for _, key := range keys {
		doc, err = appendKey(doc, key)
		if err != nil {
			return "", err
		}
	}
	separator := documentSeparator(f[path])
	if path != "" && len(f[path])+len(separator)+len(doc) <= MaxResourceFile {
		doc = slices.Concat(f[path], separator, doc)
	} else {
		path = f.unusedPath(name)
	}
	f[path] = doc
	return path, nil
}

func appendKey(stream []byte, key Resource[coreapi.Key]) ([]byte, error) {
	doc, err := Encode(key)
	if err != nil {
		return nil, err
	}
	return slices.Concat(stream, documentSeparator(stream), doc), nil
}

func documentSeparator(stream []byte) []byte {
	if bytes.HasSuffix(stream, []byte("\n")) {
		return []byte("---\n")
	}
	return []byte("\n---\n")
}

func (f Files) unusedPath(name string) string {
	stem := name
	if !ResourcePath(stem + ".yaml") {
		stem += "-1"
	}
	path := stem + ".yaml"
	for n := 1; f[path] != nil; n++ {
		path = fmt.Sprintf("%s-%d.yaml", stem, n)
	}
	return path
}

// SelectNetwork records the first Network without reformatting the Cluster or losing comments.
func (f Files) SelectNetwork(name string) error {
	return f.insertSpecField("Cluster", "", "network", name)
}

func (f Files) insertSpecField(kind, name, key, value string) error {
	id := ID(kind, name)
	rr, err := f.resources()
	if err != nil {
		return err
	}
	for _, r := range rr {
		if r.doc.ID().GroupKind() != id.GroupKind() || (name != "" && r.doc.Metadata.Name != name) {
			continue
		}
		if r.hasSpecField(key) {
			return fmt.Errorf("%s.spec.%s already exists, review it before adding a reference", kind, key)
		}
		spec := r.doc.Spec
		b := f[r.file]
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
		f[r.file] = slices.Concat(b[:offset], field, b[offset:])
		return nil
	}
	return fmt.Errorf("missing %s", kind)
}

// Put edits one resource by identity, keeping its current path and any
// neighboring documents. The default destination is used only on creation.
func (f Files) Put(kind, name, preferred string, spec any) error {
	id := ID(kind, name)
	if id.Group == "" {
		return errors.New("unknown resource kind")
	}
	rr, err := f.resources()
	if err != nil {
		return err
	}
	path := preferred
	var existing *location
	for i := range rr {
		r := &rr[i]
		if r.doc.ID() == id {
			path, existing = r.file, r
			break
		}
	}
	if !ResourcePath(path) {
		return errors.New("invalid output path")
	}
	fresh, err := Encode(NewResource(kind, name, spec))
	if err != nil {
		return err
	}
	out := fresh
	if existing != nil {
		out = slices.Concat(f[path][:existing.start], existing.withMarker(f[path], fresh), f[path][existing.end:])
	} else if len(f[path]) != 0 {
		return errors.New("new resource would overwrite an existing file")
	}
	if len(out) > MaxResourceFile {
		return errors.New("updated YAML exceeds the file limit")
	}
	f[path] = out
	return nil
}

func (r location) withMarker(b, fresh []byte) []byte {
	if bytes.HasPrefix(b[r.start:], []byte("---")) {
		return append([]byte("---\n"), fresh...)
	}
	return fresh
}

// Load compiles a complete offline inventory. Live bootstrap starts with
// a draft and obtains trust and membership from the authenticated session.
func Load(path string) (Config, error) {
	f, err := ReadFiles(path)
	if err != nil {
		return Config{}, err
	}
	return f.Compile()
}
