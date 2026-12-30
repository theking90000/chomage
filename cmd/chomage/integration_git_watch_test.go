package main

import (
	"fmt"
	"os"
	"testing"
)

func TestGitWatchIntegration(t *testing.T) {
	for _, path := range []string{"", "/git/prod"} {
		t.Run("path="+path, func(t *testing.T) { testGitWatchPath(t, path) })
	}
}
func testGitWatchPath(t *testing.T, path string) {
	repo(t)
	_, err := git(nil, "init", "-b", "main")
	check(t, err)
	data := fmt.Sprintf(`apiVersion: packages.chomage.dev/v1
kind: Repository
metadata: {name: official}
spec: {url: %q}
---
apiVersion: git.chomage.dev/v1
kind: GitSync
metadata: {name: prod}
spec: {credentials: deploy}
---
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata: {name: prod-webhook}
spec: {encrypted: placeholder}
`, testRegistry(t))
	check(t, os.WriteFile("repo.yaml", []byte(data), 0600))
	_, err = git(nil, "add", "repo.yaml")
	check(t, err)
	_, err = git(nil, "commit", "-m", "Inventory")
	check(t, err)
	invoke(t, "add git-watch", "2", "", "main", "y")
	s := invoke(t, "add git-watch", "3", "prod", "", "", "", "", "hooks.example.com", path, "y")
	w := &wizard{Session: s}
	check(t, doctorGitWatch(w))
	watch, err := s.Get(id("git", "GitWatch", "prod"))
	check(t, err)
	fields := watch.Spec()
	got, present := fields["ingress"].(spec)["path"]
	if present != (path != "") || present && got != path {
		t.Fatal(fields)
	}
	fields["credentials"] = "deploy"
	if checkGitWatch(w, "prod", fields) == nil {
		t.Fatal("accepted SSH credential")
	}
}
