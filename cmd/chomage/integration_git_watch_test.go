package main

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGitWatchIntegration(t *testing.T) {
	for _, path := range []string{"", "/custom/prod"} {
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
	if path == "" {
		path = "/git/prod"
	}
	if !present || got != path {
		t.Fatal(fields)
	}
	fields["credentials"] = "deploy"
	if checkGitWatch(w, "prod", fields) == nil {
		t.Fatal("accepted SSH credential")
	}
}

func TestWebhookSetup(t *testing.T) {
	repo(t)
	const pass = "test-password"
	invoke(t, "init", "2", "", "", pass, pass, "", "n", "n", "y")
	check(t, os.WriteFile("sync.yaml", []byte(`apiVersion: git.chomage.dev/v1
kind: GitSync
metadata: {name: prod}
spec: {credentials: deploy, url: "ssh://git@github.com/team/infra.git"}
`), 0600))
	_, err := git(nil, "add", "sync.yaml")
	check(t, err)
	_, err = git(nil, "commit", "-m", "GitSync")
	check(t, err)
	invoke(t, "add git-watch", "4", "", testRegistry(t), "main", "y")
	const token = "test-password-webhook"
	s := invoke(t, "add git-watch", "5", "prod", "", "", "", "", "hooks.example.com", "", "y", pass, token, "y")
	w := unlocked(t, s, pass)
	raw, err := w.decrypt("prod-webhook", w.op)
	check(t, err)
	if string(raw) != token {
		t.Fatal("operator did not receive webhook token")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOOK_TEST", dir)
	check(t, os.WriteFile(filepath.Join(dir, "gh"), []byte(`#!/bin/sh
set -eu
echo called >> "$HOOK_TEST/calls"
test "$1" = api && test "$2" = repos/team/infra/hooks || exit 1
case "$3" in
--paginate)
 if test -f "$HOOK_TEST/created"; then echo https://hooks.example.com/git/prod; fi ;;
--method)
 test "$*" = "api repos/team/infra/hooks --method POST --input - --silent"
 body=$(cat)
 case "$body" in
 *'"content_type":"json"'*'"insecure_ssl":"0"'*'"secret":"test-password-webhook"'*'"url":"https://hooks.example.com/git/prod"'*'"events":["push"]'*) ;;
 *) exit 1 ;;
 esac
 echo posted >> "$HOOK_TEST/created" ;;
*) exit 1 ;;
esac
`), 0700))
	var out bytes.Buffer
	w.out = &out
	w.tty = os.Stdin
	retry := func(answer string) {
		t.Helper()
		w.in = bufio.NewReader(strings.NewReader("prod\n\n" + answer + "\n"))
		check(t, addGitWatch(w))
		if strings.Contains(out.String(), token) {
			t.Fatal("secret printed")
		}
	}
	retry("")
	if _, err := os.Stat(filepath.Join(dir, "calls")); !os.IsNotExist(err) {
		t.Fatal("called gh without approval")
	}
	retry("y")
	retry("y")
	posts, err := os.ReadFile(filepath.Join(dir, "created"))
	check(t, err)
	if string(posts) != "posted\n" {
		t.Fatal("duplicate hook")
	}
	if !strings.Contains(out.String(), "already exists") {
		t.Fatal("existing hook not reported")
	}
	w.tty = nil
	w.beside = nil
	w.in = bufio.NewReader(strings.NewReader("y\n\n"))
	check(t, w.createWebhookCredential("generated", true))
	generated, err := w.decrypt("generated", w.personal)
	check(t, err)
	op, err := w.decrypt("generated", w.op)
	check(t, err)
	if len(generated) < 22 || !bytes.Equal(generated, op) || bytes.Contains(out.Bytes(), generated) {
		t.Fatal("invalid generated secret handling")
	}
}
