package main

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

func TestChartIntegrations(t *testing.T) {
	for _, chart := range []string{"metrics", "node-exporter", "kube-state-metrics", "metrics-server", "backup-scheduler"} {
		t.Run(chart, func(t *testing.T) {
			repo(t)
			_, err := git(nil, "init", "-b", "main")
			check(t, err)
			_, err = git(nil, "commit", "--allow-empty", "-m", "Initial")
			check(t, err)
			registry := testRegistry(t)
			answers := []string{"chomage", registry, "main"}
			if chart == "metrics" {
				answers = append(answers, "local-ssd", "y")
			}
			invoke(t, "add "+chart, "1", append(answers, "n")...)
			s := invoke(t, "add "+chart, "2", append(answers, "y")...)
			pkg, err := s.Get(id("packages", "Package", chart))
			check(t, err)
			want := spec{"chart": chart, "repositoryRef": spec{"name": "chomage"}, "digest": testDigest}
			if chart == "metrics" {
				want["values"] = spec{"storageClassName": "local-ssd", "clusterMetrics": true}
			}
			if !reflect.DeepEqual(pkg.Spec(), want) {
				t.Fatal(pkg.Spec())
			}
			check(t, integrations[chart].Doctor(&wizard{Session: s}))
			err = run("add "+chart, strings.NewReader(""), &bytes.Buffer{})
			if err == nil || !strings.Contains(err.Error(), "already exists") {
				t.Fatal(err)
			}
		})
	}
}

func TestMetricsRequiresStorageClass(t *testing.T) {
	for _, name := range []string{"", "Invalid Class", "a..b"} {
		if validateMetricsStorage(spec{"storageClassName": name}) == nil {
			t.Errorf("accepted %q", name)
		}
	}
}
