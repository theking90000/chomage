package main

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestRemoteStorageWizard(t *testing.T) {
	repo(t)
	_, err := git(nil, "init", "-b", "main")
	check(t, err)
	registry := fmt.Sprintf(`apiVersion: packages.chomage.dev/v1
kind: Repository
metadata: {name: official}
spec: {url: %q}
---
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata: {name: cloud}
spec: {encrypted: ZGF0YQ==}
`, testRegistry(t))
	check(t, os.WriteFile("repo.yaml", []byte(registry), 0600))
	_, err = git(nil, "add", "repo.yaml")
	check(t, err)
	_, err = git(nil, "commit", "-m", "Repository and credential")
	check(t, err)
	s := invoke(t, "add remote-storage", "2", "", "main", "y")
	pkg, err := s.Get(id("packages", "Package", "remote-storage"))
	check(t, err)
	if pkg.Spec()["digest"] != testDigest {
		t.Fatal(pkg)
	}
	invoke(t, "storage remote add", "2", "store", "bucket", "cloud", "n")
	invoke(t, "storage remote add", "3", "store", "bucket", "cloud", "y")
	invoke(t, "storage remote-class add", "4", "", "media", "bucket/media", "Shared", "y")
	s = invoke(t, "add remote-storage", "5", "store", "archive", "bucket/archive", "", "y")
	for name, policy := range map[string]string{"media": "Shared", "archive": "PerClaim"} {
		item, err := s.Get(id("storage", "RemoteStorageClass", name))
		check(t, err)
		if item.Spec()["pathPolicy"] != policy || item.Spec()["remoteRef"].(spec)["name"] != "store" {
			t.Fatal(item)
		}
	}
	check(t, doctorRemoteStorage(&wizard{Session: s}))
	for _, args := range [][]string{
		{"storage remote add", "store\nbucket\ncloud\n"},
		{"storage remote add", "other\nbucket\nmissing\n"},
		{"storage remote-class add", "store\ntest\n../bad\nShared\n"},
		{"storage remote-class add", "store\ntest\nmedia\nwrong\n"},
	} {
		var out bytes.Buffer
		if err := run(args[0], strings.NewReader(args[1]), &out); err == nil {
			t.Fatal(out.String())
		}
		_, err := cleanHead()
		check(t, err)
	}
}
