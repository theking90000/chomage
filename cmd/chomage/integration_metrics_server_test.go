package main

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

func TestMetricsServerIntegration(t *testing.T) {
	repo(t)
	_, err := git(nil, "init", "-b", "main")
	check(t, err)
	_, err = git(nil, "commit", "--allow-empty", "-m", "Initial")
	check(t, err)
	registry := testRegistry(t)
	invoke(t, "add metrics-server", "1", "chomage", registry, "main", "n")
	s := invoke(t, "add metrics-server", "2", "chomage", registry, "main", "y")
	pkg, err := s.Get(id("packages", "Package", metricsChart))
	check(t, err)
	want := spec{"chart": metricsChart, "repositoryRef": spec{"name": "chomage"}, "digest": testDigest}
	if !reflect.DeepEqual(pkg.Spec(), want) {
		t.Fatal(pkg.Spec())
	}
	check(t, doctorMetricsServer(&wizard{Session: s}))
	err = run("add metrics-server", strings.NewReader(""), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatal(err)
	}
}
