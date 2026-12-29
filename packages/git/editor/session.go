// Package editor turns logical changes to YAML declarations into a Git patch.
// A session is local to its caller. It never writes to the source repository.
package editor

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"slices"

	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/filemode"
)

// ID selects one exact declaration independently of its location.
type ID struct {
	APIVersion string
	Kind       string
	Name       string
}

var (
	versionPattern = regexp.MustCompile(`^([a-z0-9][a-z0-9.-]*/)?[a-zA-Z0-9][a-zA-Z0-9.-]*$`)
	kindPattern    = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9]*$`)
	namePattern    = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`)
)

func (id ID) valid() bool {
	return versionPattern.MatchString(id.APIVersion) && kindPattern.MatchString(id.Kind) &&
		len(id.Name) <= 253 && namePattern.MatchString(id.Name)
}

// ErrNotFound is returned by Get, Patch and Delete for an absent resource.
var ErrNotFound = errors.New("resource not found")

// Resource is a detached copy of a complete declaration. It may contain
// sensitive values. Editing the copy has no effect on the session.
type Resource map[string]any

// ID returns the declaration's exact identity.
func (r Resource) ID() ID {
	var id ID
	id.APIVersion, _ = r["apiVersion"].(string)
	id.Kind, _ = r["kind"].(string)
	meta, _ := r["metadata"].(map[string]any)
	id.Name, _ = meta["name"].(string)
	return id
}

// Spec returns the fields targeted by Patch.
func (r Resource) Spec() map[string]any {
	spec, _ := r["spec"].(map[string]any)
	return spec
}

// A Session holds a fixed commit and the caller's edits in memory.
// Successful edits are visible to subsequent calls. Failed edits change nothing.
type Session struct {
	commit    plumbing.Hash
	files     map[string]*file
	resources map[ID]*document
}

// Base returns the full commit hash the session was opened at.
func (s *Session) Base() string { return s.commit.String() }

type file struct {
	mode     filemode.FileMode
	original []byte
	docs     []*document
}

// Original documents include their opening marker. Empty YAML documents
// keep their bytes but have no resource and hence no file to edit.
// A deleted declaration keeps its original position with current == nil.
type document struct {
	file              *file
	original, current []byte
}

func (d *document) present() bool {
	return d != nil && d.file != nil && d.current != nil
}

func (f *file) empty() bool {
	return !slices.ContainsFunc(f.docs, (*document).present)
}

// Get returns the current declaration, including any edits made in this session.
func (s *Session) Get(id ID) (Resource, error) {
	doc := s.resources[id]
	if !doc.present() {
		return nil, ErrNotFound
	}
	return doc.resource()
}

// List returns all current declarations ordered by API version, kind and name.
func (s *Session) List() ([]Resource, error) {
	items := make([]Resource, 0, len(s.resources))
	for _, doc := range s.resources {
		if !doc.present() {
			continue
		}
		item, err := doc.resource()
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	slices.SortFunc(items, func(a, b Resource) int {
		x, y := a.ID(), b.ID()
		return cmp.Or(cmp.Compare(x.APIVersion, y.APIVersion), cmp.Compare(x.Kind, y.Kind), cmp.Compare(x.Name, y.Name))
	})
	return items, nil
}

// Create adds a resource with a complete spec. If beside identifies an
// existing resource, append to its file. Otherwise choose a free filename.
// Recreating an identical declaration restores it in place unless a
// different destination was requested.
func (s *Session) Create(id ID, spec map[string]any, beside *ID) error {
	return s.create(id, spec, beside, "")
}

// CreateFile starts a group of declarations in a free file named stem.yaml
// (or a numbered alternative). Use Create beside this ID for later documents.
func (s *Session) CreateFile(id ID, spec map[string]any, stem string) error {
	if !namePattern.MatchString(stem) || len(stem) > 240 {
		return errors.New("invalid file stem")
	}
	return s.create(id, spec, nil, stem)
}

func (s *Session) create(id ID, spec map[string]any, beside *ID, stem string) error {
	if !id.valid() || beside != nil && !beside.valid() {
		return errors.New("invalid resource identity")
	}

	previous := s.resources[id]
	if previous.present() {
		return errors.New("resource already exists")
	}
	data, err := encode(id, spec)
	if err != nil {
		return err
	}

	var f *file
	if beside != nil {
		if neighbor := s.resources[*beside]; neighbor.present() {
			f = neighbor.file
		}
	}
	if stem == "" && previous != nil && (f == nil || f == previous.file) && sameDeclaration(previous.original, data) {
		previous.current = previous.original
		return nil
	}
	if f == nil {
		if stem == "" {
			stem = id.Name
		}
		f = s.newFile(stem)
	}
	doc := &document{file: f, current: data}
	f.docs = append(f.docs, doc)
	s.resources[id] = doc
	return nil
}

func (s *Session) newFile(stem string) *file {
	path := stem + ".yaml"
	for i := 1; ; i++ {
		f, taken := s.files[path]
		if !taken {
			f = &file{mode: filemode.Regular}
			s.files[path] = f
			return f
		}
		// A previous deletion may have freed an existing path.
		if f != nil && f.empty() {
			return f
		}
		path = fmt.Sprintf("%s-%d.yaml", stem, i)
	}
}

// Patch applies a JSON merge patch to spec only. Objects merge recursively,
// null removes a field, and arrays and scalar values replace the old value.
func (s *Session) Patch(id ID, patch map[string]any) error {
	doc := s.resources[id]
	if !doc.present() {
		return ErrNotFound
	}
	data, err := doc.patched(patch)
	if err != nil {
		return err
	}
	doc.current = data
	return nil
}

// Delete removes one declaration. Deleting the last one removes its file.
func (s *Session) Delete(id ID) error {
	doc := s.resources[id]
	if !doc.present() {
		return ErrNotFound
	}
	doc.current = nil
	if doc.original == nil {
		f := doc.file
		i := slices.Index(f.docs, doc)
		f.docs = slices.Delete(f.docs, i, i+1)
		delete(s.resources, id)
	}
	return nil
}

func (f *file) contents() []byte {
	// Most files need no allocation, even across repeated calls to ToDiff.
	if !slices.ContainsFunc(f.docs, func(d *document) bool { return !bytes.Equal(d.original, d.current) }) {
		return f.original
	}
	if f.empty() {
		return nil
	}
	// Insert a separator for an addition only when there is a predecessor.
	var out []byte
	for _, doc := range f.docs {
		if doc.original == nil && len(out) > 0 {
			if !bytes.HasSuffix(out, []byte("\n")) {
				out = append(out, '\n')
			}
			out = append(out, "---\n"...)
		}
		out = append(out, doc.current...)
	}
	return out
}
