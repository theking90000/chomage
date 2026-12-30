package main

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestLocalStorageWizard(t *testing.T) {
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
	invoke(t, "storage local add", "2", "data", "docs", "", "", "", "n")
	s = invoke(t, "storage local add", "3", "data", "docs", "", "", "", "y")
	r, err := s.Get(id("storage", "LocalStorage", "docs"))
	check(t, err)
	if len(r.Spec()) != 1 || r.Spec()["pool"] != "data" {
		t.Fatal(r)
	}
	s = invoke(t, "storage local add", "4", "data", "photos", "family/photos", "20Gi", "family-photos", "y")
	r, err = s.Get(id("storage", "LocalStorage", "photos"))
	check(t, err)
	if r.Spec()["path"] != "family/photos" || r.Spec()["capacity"] != "20Gi" || r.Spec()["target"].(spec)["name"] != "family-photos" {
		t.Fatal(r)
	}
	check(t, doctorStorage(&wizard{Session: s}))
	for input, want := range map[string]string{
		"data\nx\nfamily\n\n\n": "overlapping paths",
		"data\nx\n../bad\n\n\n": "relative directory",
		"data\nx\n\n\ndocs\n":   "duplicate PV",
		"data\nx\n\n0Gi\n\n":    "positive",
	} {
		var out bytes.Buffer
		if err := run("storage local add", strings.NewReader(input), &out); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%v: %s", err, out.String())
		}
	}
}
