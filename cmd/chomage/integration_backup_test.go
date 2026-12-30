package main

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestBackupIntegration(t *testing.T) {
	repo(t)
	_, err := git(nil, "init", "-b", "main")
	check(t, err)
	registry := fmt.Sprintf("apiVersion: packages.chomage.dev/v1\nkind: Repository\nmetadata: {name: official}\nspec: {url: %q}\n", testRegistry(t))
	check(t, os.WriteFile("repo.yaml", []byte(registry), 0600))
	_, err = git(nil, "add", "repo.yaml")
	check(t, err)
	_, err = git(nil, "commit", "-m", "Repository")
	check(t, err)
	invoke(t, "add backup", "1", "", "main", "n")
	s := invoke(t, "add backup", "2", "", "main", "y")
	pkg, err := s.Get(id("packages", "Package", "backup"))
	check(t, err)
	fields := pkg.Spec()
	if fields["chart"] != "backup" || fields["digest"] != testDigest || fields["values"] != nil || fields["repositoryRef"].(spec)["name"] != "official" {
		t.Fatal(fields)
	}
	var out bytes.Buffer
	if err := run("add backup", strings.NewReader(""), &out); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatal(err)
	}
	check(t, doctorBackup(&wizard{Session: s}))
}
