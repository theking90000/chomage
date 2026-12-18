package intent

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
)

// Migrate makes an inline instance resource-oriented. All new documents are
// validated before writing. An interrupted migration can only reuse identical
// resources. The old root remains authoritative until the final rename.
func Migrate(dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return errors.New("instance directory inaccessible")
	}
	defer root.Close()
	original, err := readFile(root, RootFile)
	if err != nil {
		return err
	}
	var initial Config
	if err = strict(bytes.NewReader(original), &initial); err != nil {
		return err
	}
	if initial.Layout == "files" {
		_, err = Load(filepath.Join(dir, RootFile))
		return err
	}
	before, err := Decode(bytes.NewReader(original))
	if err != nil {
		return err
	}
	files, err := Split(before)
	if err != nil {
		return err
	}
	after, err := files.Compile()
	if err != nil {
		return err
	}
	before.Layout = "files"
	slices.Sort(before.RetireServices)
	if len(before.Retired) == 0 {
		before.Retired = nil
	}
	if len(before.RetireServices) == 0 {
		before.RetireServices = nil
	}
	if !reflect.DeepEqual(before, after) {
		return errors.New("refusing a migration that changes the desired state")
	}
	for _, p := range []string{"resources", "resources/machines", "resources/services"} {
		if err = root.Mkdir(p, 0755); err != nil && !errors.Is(err, os.ErrExist) {
			return errors.New("cannot prepare resource directories")
		}
		info, err := root.Lstat(p)
		if err != nil || !info.IsDir() {
			return errors.New("unsafe resource directory")
		}
	}
	for _, p := range []string{"resources/machines/.gitkeep", "resources/services/.gitkeep"} {
		files[p] = nil
	}
	for _, p := range files.Names() {
		if p == RootFile {
			continue
		}
		f, err := root.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0644)
		if errors.Is(err, os.ErrExist) {
			b, err := readFile(root, p)
			if err != nil || !bytes.Equal(b, files[p]) {
				return fmt.Errorf("preserving conflicting file %s", p)
			}
			continue
		}
		if err != nil {
			return fmt.Errorf("cannot create %s", p)
		}
		_, writeErr := f.Write(files[p])
		syncErr := f.Sync()
		closeErr := f.Close()
		if errors.Join(writeErr, syncErr, closeErr) != nil {
			return fmt.Errorf("incomplete write of %s", p)
		}
	}
	tmp, err := os.CreateTemp(dir, ".split-*.yaml")
	if err != nil {
		return errors.New("cannot stage instance root")
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(files[RootFile])
	syncErr := tmp.Sync()
	closeErr := tmp.Close()
	if errors.Join(writeErr, syncErr, closeErr) != nil {
		return errors.New("incomplete root write")
	}
	test, err := Load(tmp.Name())
	if err != nil || !reflect.DeepEqual(after, test) {
		return errors.New("unexpected files or invalid materialized instance, original root preserved")
	}
	now, err := readFile(root, RootFile)
	if err != nil || !bytes.Equal(original, now) {
		return errors.New("root changed during migration, rerun after review")
	}
	return root.Rename(filepath.Base(tmp.Name()), RootFile)
}
