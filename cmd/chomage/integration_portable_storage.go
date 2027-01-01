package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/theking90000/chomage/packages/git/editor"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/validation"
)

const portableChart = "portable-storage"

func addPortableStorage(w *wizard) error {
	key := id("packages", "Package", portableChart)
	if _, err := w.Get(key); err == nil {
		return w.addPortableClass()
	} else if !errors.Is(err, editor.ErrNotFound) {
		return err
	}
	w.stem = portableChart
	pkg, err := w.chart(portableChart)
	if err != nil {
		return err
	}
	fmt.Fprintln(w.out, "After the CRDs are installed, run chomage storage portable-class add. All CSI nodes share the same service account.")
	return w.add(key, pkg)
}

func (w *wizard) addPortableClass() error {
	pkg, err := w.Get(id("packages", "Package", portableChart))
	if err != nil || pkg.Spec()["chart"] != portableChart {
		return errors.New("declare Package/portable-storage with chomage add portable-storage first")
	}
	name := w.ask("PortableStorageClass name", "")
	if len(validation.IsDNS1123Subdomain(name)) != 0 {
		return errors.New("invalid PortableStorageClass name")
	}
	selector := w.ask("StoragePool labels (key=value,...)", "")
	selected, err := labels.ConvertSelectorToLabelsMap(selector)
	if err != nil || len(selected) != strings.Count(selector, ",")+1 {
		return errors.New("use distinct StoragePool label keys with key=value")
	}
	match := spec{}
	for k, v := range selected {
		match[k] = v
	}
	repo := w.ask("BackupRepository name", "primary")
	fields := spec{"poolSelector": spec{"matchLabels": match}, "backup": spec{"repository": repo}}
	if w.yes("Allow Optimistic recovery with possible lost writes and two active writers?", false) {
		fields["reattachPolicy"] = "Optimistic"
	}
	w.stem = portableChart
	if err := w.add(id("storage", "PortableStorageClass", name), fields); err != nil {
		return err
	}
	if err := doctorPortableStorage(w); err != nil {
		return err
	}
	fmt.Fprintf(w.out, "Use storageClassName: %s on the claim. Portable Storage routes new Pods automatically by default.\n", name)
	return nil
}

func doctorPortableStorage(w *wizard) error {
	pkg, err := w.Get(id("packages", "Package", portableChart))
	if err != nil && !errors.Is(err, editor.ErrNotFound) {
		return err
	}
	if pkg != nil && pkg.Spec()["chart"] != portableChart {
		return errors.New("unexpected Package/portable-storage chart")
	}
	all, err := w.List()
	if err != nil {
		return err
	}
	for _, r := range all {
		name := r.ID().Name
		if r.ID() != id("storage", "PortableStorageClass", name) {
			continue
		}
		if pkg == nil {
			return errors.New("declare Package/portable-storage with chomage add portable-storage first")
		}
		if _, err := w.Get(id("storage", "LocalStorageClass", name)); err == nil {
			return fmt.Errorf("StorageClass/%s also declared by LocalStorageClass", name)
		} else if !errors.Is(err, editor.ErrNotFound) {
			return err
		}
		backup, _ := r.Spec()["backup"].(spec)
		repo, _ := backup["repository"].(string)
		if _, err := w.Get(id("backup", "BackupRepository", repo)); err != nil {
			return fmt.Errorf("PortableStorageClass/%s: check BackupRepository/%s: %w", name, repo, err)
		}
		selector, _ := r.Spec()["poolSelector"].(spec)
		match, _ := selector["matchLabels"].(spec)
		if !matchesWritablePool(all, match) {
			return fmt.Errorf("PortableStorageClass/%s: matchLabels must select a writable StoragePool in Git", name)
		}
	}
	return nil
}

func matchesWritablePool(all []editor.Resource, match spec) bool {
	if len(match) == 0 {
		return false
	}
	for k, raw := range match {
		v, _ := raw.(string)
		if v == "" || len(validation.IsQualifiedName(k)) > 0 || len(validation.IsValidLabelValue(v)) > 0 {
			return false
		}
	}
pools:
	for _, p := range all {
		if p.ID() != id("storage", "StoragePool", p.ID().Name) || p.Spec()["readOnly"] == true {
			continue
		}
		metadata, _ := p["metadata"].(spec)
		values, _ := metadata["labels"].(spec)
		for k, v := range match {
			if values[k] != v {
				continue pools
			}
		}
		return true
	}
	return false
}
