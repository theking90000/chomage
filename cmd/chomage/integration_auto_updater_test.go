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
	invoke(t, "add auto-updater", "1", "", "main", "", "", "", "", "n", "n")
	s := invoke(t, "add auto-updater", "2", "", "main", "", "", "", "", "y", "stable", "semver", "^1.0.0", "12h", "n", "y")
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
