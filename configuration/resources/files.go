// Package resources reads and edits YAML declarations by group, kind and name.
package resources

import (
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
)

const MaxDocument = 1 << 20
const MaxBundle = 12 << 20
const MaxFiles = 512
const MaxResourceFile = 6 << 20

// Files holds complete YAML streams indexed by their relative paths.
// Each edit replaces a stream so a map clone is a private candidate.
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

func (f Files) UnusedPath(name string) string {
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
