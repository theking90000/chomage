package main

import (
	"errors"
	"fmt"
	"regexp"

	"github.com/theking90000/chomage/packages/git/editor"
)

func metricsIntegration(chart, hint string) integration {
	return integration{
		Add:    func(w *wizard) error { return addMetrics(w, chart, hint) },
		Doctor: func(w *wizard) error { return doctorMetrics(w, chart) },
	}
}

func addMetrics(w *wizard, chart, hint string) error {
	key := id("packages", "Package", chart)
	if _, err := w.Get(key); err == nil {
		return fmt.Errorf("Package/%s already exists", chart)
	} else if !errors.Is(err, editor.ErrNotFound) {
		return err
	}
	w.stem = chart
	fields, err := w.chart(chart)
	if err != nil {
		return err
	}
	fmt.Fprintln(w.out, hint)
	return w.add(key, fields)
}

func doctorMetrics(w *wizard, chart string) error {
	pkg, err := w.Get(id("packages", "Package", chart))
	if errors.Is(err, editor.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	fields := pkg.Spec()
	digest, _ := fields["digest"].(string)
	if fields["chart"] != chart || !regexp.MustCompile("^sha256:[a-f0-9]{64}$").MatchString(digest) {
		return fmt.Errorf("expected Package/%[1]s to pin the %[1]s chart by SHA-256 digest", chart)
	}
	ref, _ := fields["repositoryRef"].(spec)
	name, _ := ref["name"].(string)
	if name == "" {
		return fmt.Errorf("missing Package/%s repositoryRef.name", chart)
	}
	if _, err := w.Get(id("packages", "Repository", name)); err != nil {
		return fmt.Errorf("check Repository/%s: %w", name, err)
	}
	return nil
}
