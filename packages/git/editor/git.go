package editor

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"slices"

	git "github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/filemode"
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/go-git/go-git/v6/storage/memory"
)

// Open reads a local repository at a full commit hash. It ignores the index
// and working tree and closes the repository before returning.
//
// Each nonempty document in a .yaml or .yml file must have a unique ID and
// an object spec. Anchors, aliases, merge keys and explicit tags are unsupported.
// The editor does not validate resource schemas or references.
func Open(dir, commit string) (*Session, error) {
	hash, ok := plumbing.FromHex(commit)
	if !ok {
		return nil, errors.New("expected a full Git commit hash")
	}
	repo, err := git.PlainOpen(dir)
	if err != nil {
		return nil, err
	}
	defer repo.Close()
	return openCommit(repo, hash)
}

func openCommit(repo *git.Repository, hash plumbing.Hash) (*Session, error) {
	base, err := repo.CommitObject(hash)
	if err != nil {
		return nil, err
	}
	tree, err := base.Tree()
	if err != nil {
		return nil, err
	}
	s := &Session{commit: hash, files: make(map[string]*file), resources: make(map[ID]*document)}
	walk := object.NewTreeWalker(tree, true, nil)
	defer walk.Close()
	for {
		name, entry, err := walk.Next()
		if err == io.EOF {
			return s, nil
		}
		if err != nil {
			return nil, err
		}
		if ext := path.Ext(name); ext != ".yaml" && ext != ".yml" {
			continue
		}
		// Directories and submodules can also occupy a candidate filename.
		if entry.Mode == filemode.Dir || entry.Mode == filemode.Submodule {
			s.files[name] = nil
			continue
		}
		if !entry.Mode.IsRegular() && entry.Mode != filemode.Executable {
			return nil, fmt.Errorf("%q: expected a regular file", name)
		}
		blob, err := walk.Tree().TreeEntryFile(&entry)
		if err != nil {
			return nil, err
		}
		data, err := blob.Contents()
		if err != nil || int64(len(data)) != blob.Size {
			return nil, fmt.Errorf("cannot read %q", name)
		}
		f := &file{mode: entry.Mode, original: []byte(data)}
		if err := s.index(f); err != nil {
			return nil, fmt.Errorf("%q: %w", name, err)
		}
		if f.empty() {
			// Reserve empty or comment-only files without editing them.
			f = nil
		}
		s.files[name] = f
	}
}

// ToDiff returns a standalone unified Git patch from the pinned commit to
// the current session. It is empty when there are no changes. Patch context
// can include sensitive values from neighboring declarations.
func (s *Session) ToDiff() ([]byte, error) {
	store := memory.NewStorage(memory.WithObjectFormat(s.commit.Format()))
	changes, err := s.changes(store)
	if err != nil {
		return nil, err
	}
	return encodeDiff(changes)
}

func (s *Session) changes(store *memory.Storage) (object.Changes, error) {
	var changes object.Changes
	for _, name := range slices.Sorted(maps.Keys(s.files)) {
		f := s.files[name]
		if f == nil {
			continue
		}
		data := f.contents()
		if bytes.Equal(f.original, data) {
			continue
		}
		from, err := changeEntry(store, name, f.mode, f.original)
		if err != nil {
			return nil, err
		}
		to, err := changeEntry(store, name, f.mode, data)
		if err != nil {
			return nil, err
		}
		changes = append(changes, &object.Change{From: from, To: to})
	}
	return changes, nil
}

func encodeDiff(changes object.Changes) ([]byte, error) {
	patch, err := changes.Patch()
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	if err := patch.Encode(&b); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// go-git reads each change through its parent tree. A one-entry tree in
// memory gives it the exact blob and mode without writing Git objects to disk.
func changeEntry(store *memory.Storage, name string, mode filemode.FileMode, data []byte) (object.ChangeEntry, error) {
	if len(data) == 0 {
		return object.ChangeEntry{}, nil
	}
	blob := store.NewEncodedObject()
	blob.SetType(plumbing.BlobObject)
	w, err := blob.Writer()
	if err != nil {
		return object.ChangeEntry{}, err
	}
	_, err = w.Write(data)
	if err = errors.Join(err, w.Close()); err != nil {
		return object.ChangeEntry{}, err
	}
	hash, err := store.SetEncodedObject(blob)
	if err != nil {
		return object.ChangeEntry{}, err
	}
	entry := object.TreeEntry{Name: path.Base(name), Mode: mode, Hash: hash}
	tree := object.Tree{Entries: []object.TreeEntry{entry}}
	raw := store.NewEncodedObject()
	if err := tree.Encode(raw); err != nil {
		return object.ChangeEntry{}, err
	}
	parent, err := object.DecodeTree(store, raw)
	return object.ChangeEntry{Name: name, Tree: parent, TreeEntry: entry}, err
}
