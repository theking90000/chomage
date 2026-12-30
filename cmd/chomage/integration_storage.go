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
		return w.addLocalStorage()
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

func (w *wizard) addLocalStorage() error {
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
	name := w.ask("LocalStorage name", "")
	if len(validation.IsDNS1123Subdomain(name)) != 0 {
		return errors.New("invalid LocalStorage name")
	}
	sp := spec{"pool": pool}
	relative := w.ask("Relative directory (existing contents will be exposed)", name)
	if relative != name {
		sp["path"] = relative
	}
	if capacity := strings.TrimSpace(w.read("PV capacity (blank for pool size, no quota)", false)); capacity != "" {
		sp["capacity"] = capacity
	}
	target := w.ask("PersistentVolume name", name)
	if target != name {
		sp["target"] = spec{"name": target}
	}
	w.stem = "storage"
	if err := w.add(id("storage", "LocalStorage", name), sp); err != nil {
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
	seen := map[string]config.Allocation{}
	for _, item := range all {
		name := item.ID().Name
		if item.ID() != id("storage", "LocalStorage", name) {
			continue
		}
		if pkg == nil {
			return errors.New("declare Package/storage with chomage add storage first")
		}
		a, err := config.Parse(name, item.Spec())
		if err != nil {
			return fmt.Errorf("LocalStorage/%s: %w", name, err)
		}
		pool, err := w.Get(id("storage", "StoragePool", a.Pool))
		if err != nil {
			return fmt.Errorf("LocalStorage/%s: check StoragePool/%s: %w", name, a.Pool, err)
		}
		if pool.Spec()["readOnly"] == true {
			return fmt.Errorf("StoragePool/%s is read-only", a.Pool)
		}
		for other, b := range seen {
			if err := a.Conflict(b); err != nil {
				return fmt.Errorf("LocalStorage/%s and %s: %w", name, other, err)
			}
		}
		seen[name] = a
	}
	return nil
}
