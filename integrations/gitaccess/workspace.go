package gitaccess

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"

	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
)

// Bind the handle to exact bytes, including comments and file layout. The
// semantic Config alone cannot identify the operator's original edits.
func fingerprint(files resources.Files) [32]byte {
	h := sha256.New()
	for _, name := range files.Names() {
		fmt.Fprintf(h, "%d:%s:%d:", len(name), name, len(files[name]))
		h.Write(files[name])
	}
	var digest [32]byte
	h.Sum(digest[:0])
	return digest
}

var errWorkspace = errors.New("instance must contain only regular YAML resources and an unchanged tracked README.md")

// inspect compares raw files and index entries, without trusting Git's stat
// cache or invoking a clean filter on a user-controlled worktree.
func (r *Checkout) inspect(ctx context.Context, c instance.Config, editable bool) error {
	tracked, err := r.tree(ctx, r.commit)
	if err != nil {
		return err
	}
	index, err := r.index(ctx)
	if err != nil {
		return err
	}
	r.staged = !maps.Equal(index, tracked)
	if r.staged && !editable {
		return errors.New("commit staged changes before reconciliation")
	}
	if index["README.md"] != tracked["README.md"] {
		return errWorkspace
	}
	files, err := resources.ReadFiles(r.dir)
	if err != nil {
		return err
	}
	source, err := instance.Draft(files)
	if err != nil || !reflect.DeepEqual(source, c) {
		return errors.New("configuration changed during observation, rerun bootstrap")
	}
	if err = r.inventory(ctx, files, tracked["README.md"]); err != nil {
		return err
	}
	if r.staged || !editable {
		// A non-HEAD index must match the complete workspace. Never take
		// only selected paths or overwrite a partially staged file.
		delete(index, "README.md")
		if len(index) != len(files) {
			return errors.New("incomplete or partially staged YAML inventory")
		}
		for name, data := range files {
			if index[name] == "" {
				return errors.New("untracked or partially staged YAML inventory")
			}
			blob, err := r.git(ctx, nil, "cat-file", "blob", index[name])
			if err != nil || !bytes.Equal(blob, data) {
				return errors.New("YAML differs from the Git index, commit or unstage partial edits")
			}
		}
	}
	r.files = fingerprint(files)
	return nil
}

func (r Checkout) inventory(ctx context.Context, files resources.Files, readme string) error {
	root, err := os.OpenRoot(r.dir)
	if err != nil {
		return errWorkspace
	}
	defer root.Close()
	seen := 0
	err = fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return errWorkspace
		}
		if path == "." {
			return nil
		}
		if path == ".git" {
			if d.IsDir() {
				return fs.SkipDir
			}
			if d.Type().IsRegular() {
				return nil
			}
			return errWorkspace
		}
		if strings.HasPrefix(d.Name(), ".") {
			return errWorkspace
		}
		if d.IsDir() {
			return nil
		}
		info, e := d.Info()
		if e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 != 0 {
			return errWorkspace
		}
		if path == "README.md" && readme != "" {
			return nil
		}
		if files[path] == nil {
			return errWorkspace
		}
		seen++
		return nil
	})
	if err != nil || seen != len(files) {
		return errWorkspace
	}
	ignored, err := r.git(ctx, nil, "ls-files", "--others", "--ignored", "--exclude-standard", "-z")
	if err != nil || len(ignored) != 0 {
		return errors.New("ignored files in the instance checkout")
	}
	if readme != "" {
		f, err := root.OpenFile("README.md", os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			return errWorkspace
		}
		defer f.Close()
		blob, err := r.git(ctx, nil, "cat-file", "blob", readme)
		if err != nil {
			return errWorkspace
		}
		raw, err := io.ReadAll(io.LimitReader(f, int64(len(blob))+1))
		if err != nil || !bytes.Equal(raw, blob) {
			return errWorkspace
		}
	}
	return nil
}

// Git's own checkout must not transform approved bytes through an attribute
// from .git/info/attributes. System and user attributes are already disabled.
func (r Checkout) writable(ctx context.Context, files resources.Files) (string, error) {
	meta, err := r.text(ctx, "rev-parse", "--absolute-git-dir")
	if err != nil || !filepath.IsAbs(meta) {
		return "", errors.New("cannot establish the Git directory")
	}
	for _, state := range []string{"index.lock", "HEAD.lock", "refs/heads/main.lock", "MERGE_HEAD", "REVERT_HEAD", "CHERRY_PICK_HEAD", "rebase-merge", "rebase-apply", "sequencer"} {
		if _, err := os.Lstat(filepath.Join(meta, state)); !errors.Is(err, os.ErrNotExist) {
			return "", errors.New("another Git operation is in progress")
		}
	}
	names := []byte(strings.Join(files.Names(), "\x00") + "\x00")
	out, err := r.git(ctx, names, "check-attr", "--all", "--stdin", "-z")
	if err != nil || len(out) != 0 {
		return "", errors.New("Git attributes may alter the approved YAML")
	}
	return meta, nil
}
