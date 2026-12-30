package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/theking90000/chomage/applications/storage/config"
	"github.com/theking90000/chomage/packages/git/editor"
	"k8s.io/apimachinery/pkg/util/validation"
)

func addStorage(w *wizard) error {
	key := id("packages", "Package", "storage")
	if _, err := w.Get(key); err == nil {
		return w.addLocalStorageClass()
	} else if !errors.Is(err, editor.ErrNotFound) {
		return err
	}
	w.stem = "storage"
	pkg, err := w.chart("storage")
	if err != nil {
		return err
	}
	return w.add(key, pkg)
}

func (w *wizard) addLocalStorageClass() error {
	pkg, err := w.Get(id("packages", "Package", "storage"))
	if err != nil || pkg.Spec()["chart"] != "storage" {
		return errors.New("declare Package/storage with chomage add storage first")
	}
	all, err := w.List()
	if err != nil {
		return err
	}
	var names []string
	for _, item := range all {
		if item.ID() == id("storage", "StoragePool", item.ID().Name) && item.Spec()["readOnly"] != true {
			names = append(names, item.ID().Name)
		}
	}
	if len(names) == 0 {
		return errors.New("declare a writable pool with chomage storage pool add first")
	}
	slices.Sort(names)
	pool := w.ask("StoragePool ("+strings.Join(names, ", ")+")", "")
	if !slices.Contains(names, pool) {
		return errors.New("select a writable StoragePool")
	}
	name := w.ask("LocalStorageClass name", "")
	if len(validation.IsDNS1123Subdomain(name)) != 0 {
		return errors.New("invalid LocalStorageClass name")
	}
	sp := spec{"pool": pool}
	if parent := strings.TrimSpace(w.read("Base directory (blank for pool root)", false)); parent != "" {
		sp["basePath"] = parent
	}
	w.stem = "storage"
	if err := w.add(id("storage", "LocalStorageClass", name), sp); err != nil {
		return err
	}
	return doctorStorage(w)
}

func doctorStorage(w *wizard) error {
	pkg, err := w.Get(id("packages", "Package", "storage"))
	if err != nil && !errors.Is(err, editor.ErrNotFound) {
		return err
	}
	if pkg != nil && pkg.Spec()["chart"] != "storage" {
		return errors.New("unexpected Package/storage chart")
	}
	all, err := w.List()
	if err != nil {
		return err
	}

	for _, item := range all {
		name := item.ID().Name
		if item.ID() != id("storage", "LocalStorageClass", name) {
			continue
		}
		if pkg == nil {
			return errors.New("declare Package/storage with chomage add storage first")
		}
		sp := item.Spec()
		poolName, _ := sp["pool"].(string)
		if v, ok := sp["basePath"]; ok {
			parent, _ := v.(string)
			if !config.ValidPath(parent) {
				return fmt.Errorf("LocalStorageClass/%s: use a relative basePath without dot or empty components", name)
			}
		}
		pool, err := w.Get(id("storage", "StoragePool", poolName))
		if err != nil {
			return fmt.Errorf("LocalStorageClass/%s: check StoragePool/%s: %w", name, poolName, err)
		}
		if pool.Spec()["readOnly"] == true {
			return fmt.Errorf("StoragePool/%s is read-only", poolName)
		}
	}
	return nil
}
