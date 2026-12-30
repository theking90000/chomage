package main

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestLocalStorageClassWizard(t *testing.T) {
	repo(t)
	_, err := git(nil, "init", "-b", "main")
	check(t, err)
	registry := fmt.Sprintf("apiVersion: packages.chomage.dev/v1\nkind: Repository\nmetadata: {name: official}\nspec: {url: %q}\n", testRegistry(t))
	check(t, os.WriteFile("repo.yaml", []byte(registry+"---\napiVersion: storage.chomage.dev/v1\nkind: StoragePool\nmetadata: {name: data}\nspec: {machine: beacon, system: {}}\n"), 0600))
	_, err = git(nil, "add", "repo.yaml")
	check(t, err)
	_, err = git(nil, "commit", "-m", "Repository and pool")
	check(t, err)
	s := invoke(t, "add storage", "2", "", "main", "y")
	pkg, err := s.Get(id("packages", "Package", "storage"))
	check(t, err)
	if pkg.Spec()["chart"] != "storage" || pkg.Spec()["digest"] != testDigest {
		t.Fatal(pkg)
	}
	invoke(t, "storage class add", "2", "data", "docs", "", "n")
	s = invoke(t, "storage class add", "3", "data", "docs", "", "y")
	r, err := s.Get(id("storage", "LocalStorageClass", "docs"))
	check(t, err)
	if len(r.Spec()) != 1 || r.Spec()["pool"] != "data" {
		t.Fatal(r)
	}
	s = invoke(t, "storage class add", "4", "data", "photos", "family/photos", "y")
	r, err = s.Get(id("storage", "LocalStorageClass", "photos"))
	check(t, err)
	if r.Spec()["basePath"] != "family/photos" || len(r.Spec()) != 2 {
		t.Fatal(r)
	}
	check(t, doctorStorage(&wizard{Session: s}))
	var out bytes.Buffer
	if err := run("storage class add", strings.NewReader("data\nx\n../bad\n"), &out); err == nil || !strings.Contains(err.Error(), "relative basePath") {
		t.Fatal(err, out.String())
	}
}
