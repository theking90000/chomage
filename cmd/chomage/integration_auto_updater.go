package main

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/theking90000/chomage/applications/auto-updater/policy"
	"github.com/theking90000/chomage/packages/git/editor"
)

const updaterChart = "auto-updater"

func addAutoUpdater(w *wizard) error {
	key := id("packages", "Package", updaterChart)
	if _, err := w.Get(key); err == nil {
		return errors.New("Package/auto-updater already exists, edit values.policies in Git")
	} else if !errors.Is(err, editor.ErrNotFound) {
		return err
	}
	target := id("packages", "Package", editorChart)
	if pkg, err := w.Get(target); err != nil || pkg.Spec()["chart"] != editorChart {
		return errors.New("run chomage add git-editor first")
	}
	w.beside = &target
	fields, err := w.chart(updaterChart)
	if err != nil {
		return err
	}
	rules := spec{}
	for {
		name := w.ask("Policy name", "rolling")
		if _, ok := rules[name]; ok {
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
		fmt.Fprintf(w.out, "Opt in a Package with metadata.annotations[%q] = %q\n", policy.Annotation, name)
		if !w.yes("Add another policy?", false) {
			break
		}
	}
	fields["values"] = spec{"policies": rules}
	return w.add(key, fields)
}

func doctorAutoUpdater(w *wizard) error {
	pkg, err := w.Get(id("packages", "Package", updaterChart))
	if errors.Is(err, editor.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if pkg.Spec()["chart"] != updaterChart {
		return errors.New("unexpected Package/auto-updater chart")
	}
	values, _ := pkg.Spec()["values"].(spec)
	if values["editorURL"] == nil {
		if _, err := w.Get(id("packages", "Package", editorChart)); err != nil {
			return errors.New("missing Package/git-editor")
		}
	}
	raw, err := json.Marshal(values["policies"])
	if err != nil {
		return err
	}
	rules, err := policy.Decode(raw)
	if err != nil {
		return err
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
