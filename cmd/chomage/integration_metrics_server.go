package main

import (
	"errors"
	"fmt"
	"regexp"

	"github.com/theking90000/chomage/packages/git/editor"
)

const metricsChart = "metrics-server"

func addMetricsServer(w *wizard) error {
	key := id("packages", "Package", metricsChart)
	if _, err := w.Get(key); err == nil {
		return errors.New("Package/metrics-server already exists")
	} else if !errors.Is(err, editor.ErrNotFound) {
		return err
	}
	w.stem = metricsChart
	fields, err := w.chart(metricsChart)
	if err != nil {
		return err
	}
	fmt.Fprintln(w.out, "Check that the operator provides FirewallPolicy and kubelet certificates cover node internal IPs. After syncing, run kubectl top nodes.")
	return w.add(key, fields)
}

func doctorMetricsServer(w *wizard) error {
	pkg, err := w.Get(id("packages", "Package", metricsChart))
	if errors.Is(err, editor.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	fields := pkg.Spec()
	digest, _ := fields["digest"].(string)
	if fields["chart"] != metricsChart || !regexp.MustCompile("^sha256:[a-f0-9]{64}$").MatchString(digest) {
		return errors.New("expected Package/metrics-server to pin the metrics-server chart by SHA-256 digest")
	}
	ref, _ := fields["repositoryRef"].(spec)
	name, _ := ref["name"].(string)
	if name == "" {
		return errors.New("missing Package/metrics-server repositoryRef.name")
	}
	if _, err := w.Get(id("packages", "Repository", name)); err != nil {
		return fmt.Errorf("check Repository/%s: %w", name, err)
	}
	return nil
}
