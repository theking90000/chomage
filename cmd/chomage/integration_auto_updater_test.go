package main

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestAutoUpdaterIntegration(t *testing.T) {
	repo(t)
	_, err := git(nil, "init", "-b", "main")
	check(t, err)
	declarations := fmt.Sprintf(`apiVersion: packages.chomage.dev/v1
kind: Repository
metadata: {name: official}
spec: {url: %q}
---
apiVersion: packages.chomage.dev/v1
kind: Package
metadata:
  name: git-editor
  annotations:
    updater.chomage.dev/policy: stable
spec:
  chart: git-editor
  repositoryRef: {name: official}
  digest: %q
`, testRegistry(t), testDigest)
	check(t, os.WriteFile("apps.yaml", []byte(declarations), 0600))
	_, err = git(nil, "add", "apps.yaml")
	check(t, err)
	_, err = git(nil, "commit", "-m", "Add editor")
	check(t, err)
	var output bytes.Buffer
	if err := run("add auto-updater", strings.NewReader("\nmain\nrolling\ntag\nmain\n0m\n"), &output); err == nil || !strings.Contains(err.Error(), "interval") {
		t.Fatal(err, output.String())
	}
	invoke(t, "add auto-updater", "1", "", "main", "", "", "", "", "n", "n", "n")
	s := invoke(t, "add auto-updater", "2", "", "main", "", "", "", "", "y", "stable", "semver", "^1.0.0", "12h", "n", "n", "n", "y")
	updater, err := s.Get(id("packages", "Package", "auto-updater"))
	check(t, err)
	rules := updater.Spec()["values"].(spec)["policies"].(spec)
	if rules["rolling"].(spec)["tag"] != "main" || rules["stable"].(spec)["semver"] != "^1.0.0" {
		t.Fatal(rules)
	}
	w := wizard{Session: s, out: &output}
	check(t, doctorAutoUpdater(&w))
	check(t, s.Patch(updater.ID(), spec{"values": spec{"policies": spec{"stable": nil}}}))
	if err := doctorAutoUpdater(&w); err == nil || !strings.Contains(err.Error(), "unknown update policy") {
		t.Fatal(err)
	}
}

func TestPolicyAssignments(t *testing.T) {
	repo(t)
	_, err := git(nil, "init", "-b", "main")
	check(t, err)
	data := fmt.Sprintf(`apiVersion: packages.chomage.dev/v1
kind: Repository
metadata: {name: official}
spec: {url: %q}
---
apiVersion: packages.chomage.dev/v1
kind: Package
metadata: {name: git-editor, annotations: {owner: admin}}
spec: {chart: git-editor, digest: %q}
`, testRegistry(t), testDigest)
	check(t, os.WriteFile("apps.yaml", []byte(data), 0600))
	_, err = git(nil, "add", "apps.yaml")
	check(t, err)
	_, err = git(nil, "commit", "-m", "Setup")
	check(t, err)
	// Select both packages, cancel the commit, then repeat.
	answers := []string{"", "main", "", "", "", "", "n", "y", "y", "y"}
	invoke(t, "add auto-updater", "1", append(answers, "n")...)
	s := invoke(t, "add auto-updater", "2", append(answers, "y")...)
	assertPolicy := func(name, want string) {
		t.Helper()
		r, err := s.Get(id("packages", "Package", name))
		check(t, err)
		annotations, _ := r["metadata"].(spec)["annotations"].(spec)
		got, _ := annotations["updater.chomage.dev/policy"].(string)
		if got != want {
			t.Fatalf("%s policy = %q, want %q", name, got, want)
		}
		if name == "git-editor" && (annotations["owner"] != "admin" || r.Spec()["digest"] != testDigest) {
			t.Fatal("existing fields changed")
		}
	}
	assertPolicy("git-editor", "rolling")
	assertPolicy("auto-updater", "rolling")
	s = invoke(t, "add edge", "3", "", "main", "", "y")
	assertPolicy("edge", "")
	s = invoke(t, "add auto-updater", "4", "stable", "semver", "", "", "n", "y", "y", "y")
	assertPolicy("edge", "stable")
	assertPolicy("git-editor", "rolling")
	s = invoke(t, "add dns", "5", "", "main", "y", "0", "2", "y")
	assertPolicy("dns", "stable")
	check(t, doctorAutoUpdater(&wizard{Session: s, out: &bytes.Buffer{}}))
}
