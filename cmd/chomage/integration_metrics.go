package main

import (
	"errors"
	"fmt"
	"regexp"

	"github.com/theking90000/chomage/packages/git/editor"
	"k8s.io/apimachinery/pkg/util/validation"
)

func chartIntegration(chart, hint string) integration {
	return integration{
		Add:    func(w *wizard) error { return addChartPackage(w, chart, hint) },
		Doctor: func(w *wizard) error { return doctorChartPackage(w, chart) },
	}
}

func addChartPackage(w *wizard, chart, hint string) error {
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
	if chart == "metrics" {
		values := spec{"storageClassName": w.ask("Prometheus storage class name", "")}
		if w.yes("Collect kubelet metrics for all namespaces and schedule Prometheus on control-plane nodes?", false) {
			values["clusterMetrics"] = true
		}
		if err := validateMetricsStorage(values); err != nil {
			return err
		}
		fields["values"] = values
	}
	if chart == "grafana" {
		values, err := grafanaValues(w)
		if err != nil {
			return err
		}
		fields["values"] = values
	}
	fmt.Fprintln(w.out, hint)
	return w.add(key, fields)
}

func doctorChartPackage(w *wizard, chart string) error {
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
	if chart == "metrics" {
		values, _ := fields["values"].(spec)
		if err := validateMetricsStorage(values); err != nil {
			return err
		}
	}
	if chart == "grafana" {
		values, _ := fields["values"].(spec)
		if err := checkGrafana(w, values, false); err != nil {
			return err
		}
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

func validateMetricsStorage(values spec) error {
	name, _ := values["storageClassName"].(string)
	if len(validation.IsDNS1123Subdomain(name)) != 0 {
		return errors.New("Package/metrics requires a valid StorageClass name in spec.values.storageClassName")
	}
	return nil
}
