package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"

	"github.com/theking90000/chomage/applications/auto-updater/policy"
	"github.com/theking90000/chomage/packages/git/editor"
)

const updaterChart = "auto-updater"

func addAutoUpdater(w *wizard) error {
	key := id("packages", "Package", updaterChart)
	pkg, err := w.Get(key)
	var fields spec
	var existing map[string]policy.Policy
	switch {
	case errors.Is(err, editor.ErrNotFound):
		target := id("packages", "Package", editorChart)
		if pkg, err := w.Get(target); err != nil || pkg.Spec()["chart"] != editorChart {
			return errors.New("run chomage add git-editor first")
		}
		w.beside = &target
		fields, err = w.chart(updaterChart)
	case err == nil:
		existing, err = updatePolicies(pkg)
	}
	if err != nil {
		return err
	}
	rules := spec{}
	var names []string
	for {
		def := "rolling"
		if _, ok := existing[def]; ok || rules[def] != nil {
			def = ""
		}
		name := w.ask("Policy name", def)
		if _, ok := existing[name]; ok || rules[name] != nil {
			return fmt.Errorf("duplicate policy %s", name)
		}
		p := policy.Policy{}
		switch w.ask("Track tag or semver", "tag") {
		case "tag":
			p.Tag = w.ask("Exact tag", "main")
		case "semver":
			p.Semver = w.ask("SemVer constraint", "^1.0.0")
		default:
			return errors.New("expected tag or semver")
		}
		p.Interval = w.ask("Scan interval", "1h")
		if w.err != nil {
			return w.err
		}
		if err := p.Validate(name); err != nil {
			return err
		}
		rules[name] = p
		names = append(names, name)
		if !w.yes("Add another policy?", false) {
			break
		}
	}
	if fields != nil {
		fields["values"] = spec{"policies": rules}
		if err := w.add(key, fields); err != nil {
			return err
		}
	} else {
		if err := w.Patch(key, spec{"values": spec{"policies": rules}}); err != nil {
			return err
		}
		w.changed = append(w.changed, key)
	}
	for _, name := range names {
		if err := w.offerPackages(name); err != nil {
			return err
		}
	}
	return w.err
}

func doctorAutoUpdater(w *wizard) error {
	pkg, err := w.Get(id("packages", "Package", updaterChart))
	if errors.Is(err, editor.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	rules, err := updatePolicies(pkg)
	if err != nil {
		return err
	}
	values, _ := pkg.Spec()["values"].(spec)
	if values["editorURL"] == nil {
		if _, err := w.Get(id("packages", "Package", editorChart)); err != nil {
			return errors.New("missing Package/git-editor")
		}
	}
	all, err := w.List()
	if err != nil {
		return err
	}
	for _, r := range all {
		if r.ID() != id("packages", "Package", r.ID().Name) {
			continue
		}
		meta, _ := r["metadata"].(spec)
		annotations, _ := meta["annotations"].(spec)
		if k, ok := annotations[policy.Annotation]; ok {
			name, _ := k.(string)
			if _, exists := rules[name]; !exists {
				return fmt.Errorf("Package/%s references unknown update policy %q", r.ID().Name, name)
			}
		}
	}
	fmt.Fprintf(w.out, "✓ Auto Updater has %d policies\n", len(rules))
	return nil
}

func updatePolicies(pkg editor.Resource) (map[string]policy.Policy, error) {
	if pkg.Spec()["chart"] != updaterChart {
		return nil, errors.New("unexpected Package/auto-updater chart")
	}
	values, _ := pkg.Spec()["values"].(spec)
	raw, err := json.Marshal(values["policies"])
	if err != nil {
		return nil, err
	}
	return policy.Decode(raw)
}

func (w *wizard) offerPolicy(key editor.ID) error {
	pkg, err := w.Get(id("packages", "Package", updaterChart))
	if errors.Is(err, editor.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	rules, err := updatePolicies(pkg)
	if err != nil {
		fmt.Fprintf(w.out, "Cannot offer automatic updates: %v\n", err)
		return nil
	}
	if len(rules) == 0 || !w.yes("Configure automatic updates for Package/"+key.Name+"?", false) {
		return w.err
	}
	names := slices.Sorted(maps.Keys(rules))
	for i, name := range names {
		p := rules[name]
		selector := "tag " + p.Tag
		if p.Semver != "" {
			selector = "semver " + p.Semver
		}
		fmt.Fprintf(w.out, "  %d. %s (%s, every %s)\n", i+1, name, selector, p.Interval)
	}
	for w.err == nil {
		n, err := strconv.Atoi(w.ask("Policy number", ""))
		if err == nil && n > 0 && n <= len(names) {
			w.assignPolicy(key, names[n-1])
			break
		}
		fmt.Fprintf(w.out, "Choose a number from 1 to %d.\n", len(names))
	}
	return w.err
}

func (w *wizard) offerPackages(name string) error {
	all, err := w.List()
	if err != nil {
		return err
	}
	var available []editor.ID
	for _, r := range all {
		key := r.ID()
		if key != id("packages", "Package", key.Name) || w.updates[key] != "" {
			continue
		}
		meta, _ := r["metadata"].(spec)
		annotations, ok := meta["annotations"].(spec)
		if !ok && meta["annotations"] != nil {
			continue
		}
		if _, assigned := annotations[policy.Annotation]; !assigned {
			available = append(available, key)
		}
	}
	if len(available) > 0 && w.yes("Apply policy "+name+" to packages?", false) {
		for _, key := range available {
			if w.yes("Apply "+name+" to Package/"+key.Name+"?", false) {
				w.assignPolicy(key, name)
			}
		}
	}
	return w.err
}

func (w *wizard) assignPolicy(key editor.ID, name string) {
	if w.updates == nil {
		w.updates = make(map[editor.ID]string)
	}
	w.updates[key] = name
}
