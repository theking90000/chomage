package main

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

func TestMetricsIntegrations(t *testing.T) {
	for _, chart := range []string{"metrics", "metrics-server"} {
		t.Run(chart, func(t *testing.T) {
			repo(t)
			_, err := git(nil, "init", "-b", "main")
			check(t, err)
			_, err = git(nil, "commit", "--allow-empty", "-m", "Initial")
			check(t, err)
			registry := testRegistry(t)
			invoke(t, "add "+chart, "1", "chomage", registry, "main", "n")
			s := invoke(t, "add "+chart, "2", "chomage", registry, "main", "y")
			pkg, err := s.Get(id("packages", "Package", chart))
			check(t, err)
			want := spec{"chart": chart, "repositoryRef": spec{"name": "chomage"}, "digest": testDigest}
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
