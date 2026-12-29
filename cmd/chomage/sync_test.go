package main

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestRemoteDetection(t *testing.T) {
	for _, raw := range []string{"git@github.com:team/prod.git", "https://github.com/team/prod", "ssh://git@github.com/team/prod.git"} {
		got, err := sshURL(raw)
		check(t, err)
		if got != "ssh://git@github.com/team/prod.git" {
			t.Fatal(got)
		}
	}
	for _, raw := range []string{"https://token@github.com/team/prod", "ssh://git:password@github.com/team/prod", "https://github.com/org/repo?secret", "ssh://git@github.com/org/..", "file:///tmp/test"} {
		if _, err := sshURL(raw); err == nil {
			t.Fatal("unsafe URL accepted")
		}
	}
	repo(t)
	check(t, initialize())
	_, err := git(nil, "remote", "add", "origin", "https://github.com/team/prod")
	check(t, err)
	name, remote, err := localRemote()
	check(t, err)
	if name != "origin" || githubRepo(remote) != "team/prod" {
		t.Fatal(name, remote)
	}
	_, err = git(nil, "remote", "set-url", "--push", "origin", "git@github.com:other/repo")
	check(t, err)
	if pushMatches(name, remote) {
		t.Fatal("unexpected push URL accepted")
	}
}

func hostFile(t *testing.T, host string) string {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	check(t, err)
	key, err := ssh.NewPublicKey(pub)
	check(t, err)
	path := filepath.Join(t.TempDir(), "known_hosts")
	check(t, os.WriteFile(path, []byte(host+" "+string(ssh.MarshalAuthorizedKey(key))), 0600))
	return path
}

func TestAddSyncLater(t *testing.T) {
	repo(t)
	const pass = "test-password"
	initial := invoke(t, "init", "2", "", "", pass, pass, "", "n", "n", "y")
	identity := id("credentials", "Credential", "prod-operator")
	before, err := initial.Get(identity)
	check(t, err)
	configured := invoke(t, "operator add", "3", pass, "", testRegistry(t), "main", "n", "y")
	pkg, err := configured.Get(id("packages", "Package", "chomage-operator"))
	check(t, err)
	if operatorIdentity(pkg.Spec()) != "prod-operator" {
		t.Fatal("missing operator identity without GitSync")
	}
	_, err = git(nil, "branch", "-m", "infra")
	check(t, err)
	_, err = git(nil, "remote", "add", "origin", "https://github.com/team/prod")
	check(t, err)
	s := invoke(t, "git sync", "4", pass, "", "", "y", "y", hostFile(t, "github.com"), "y")
	after, err := s.Get(identity)
	check(t, err)
	if before.Spec()["encrypted"] != after.Spec()["encrypted"] {
		t.Fatal("GitSync replaced the original cluster identity")
	}
	sync, err := s.Get(id("git", "GitSync", "prod-sync"))
	check(t, err)
	if sync.Spec()["branch"] != "infra" || sync.Spec()["url"] != "ssh://git@github.com/team/prod.git" {
		t.Fatal(sync.Spec())
	}
	invoke(t, "git sync", "4", pass)
	invoke(t, "operator add", "4", pass)
}

// Exercise a real Git push against a temporary bare repository. Neither the
// GitHub CLI nor the SSH transport can reach a live repository in this test.
func TestGitHubRepair(t *testing.T) {
	repo(t)
	check(t, initialize())
	dir := t.TempDir()
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("TEST_DIR", dir)
	t.Setenv("GIT_SSH_COMMAND", filepath.Join(dir, "ssh"))
	t.Setenv("GIT_SSH_VARIANT", "ssh")
	_, err := git(nil, "init", "--bare", filepath.Join(dir, "remote"))
	check(t, err)
	check(t, os.WriteFile(filepath.Join(dir, "ssh"), []byte(`#!/bin/sh
case "$*" in
 *git-upload-pack*) exec git upload-pack "$TEST_DIR/remote";;
 *git-receive-pack*) echo push >> "$TEST_DIR/writes"; exec git receive-pack "$TEST_DIR/remote";;
 *) exit 1;;
esac
`), 0700))
	check(t, os.WriteFile(filepath.Join(dir, "gh"), []byte(`#!/bin/sh
set -eu
cd "$TEST_DIR"
case "$*" in
 'api user '*) echo team;;
 'repo create team/prod --private') echo create >> writes;;
 'api repos/team/prod --jq .visibility') test -f writes; echo private;;
 'api repos/team/prod/keys --paginate '*) if test -f key; then cat key; fi;;
 'api repos/team/prod/keys -f title=chomage-prod-deploy -f key=ssh-ed25519 '*)
 test "$8" = read_only=true
 echo add >> writes
 printf '%s\ttrue\n' "${6#key=}" > key;;
 'api repos/team/prod/keys -f title=chomage-prod-write -f key=ssh-ed25519 '*)
 test "$8" = read_only=false
 printf '%s\tfalse\n' "${6#key=}" > key;;
 'config get git_protocol --host github.com') echo ssh;;
 *) exit 1;;
esac
`), 0700))
	head, err := cleanHead()
	check(t, err)
	var out bytes.Buffer
	w := wizard{tty: os.Stdin, in: bufio.NewReader(strings.NewReader("y\n\ny\ny\n")), out: &out}
	target, create, err := w.repository("prod")
	check(t, err)
	if !create {
		t.Fatal(out.String())
	}
	p := &syncPlan{url: target, branch: "main", title: "chomage-prod-deploy", public: "ssh-ed25519 example", create: true}
	w.syncPlan = p
	check(t, w.finish(head))
	p.create = false
	check(t, w.finish(head))
	if w.err != nil {
		t.Fatal("unexpected repeat prompt", out.String())
	}
	var report bytes.Buffer
	check(t, run("doctor", strings.NewReader(""), &report))
	for _, want := range []string{"GitHub account team", "GitHub visibility private", "Branch published"} {
		if !strings.Contains(report.String(), want) {
			t.Fatal(report.String())
		}
	}
	check(t, os.Remove(filepath.Join(dir, "key")))
	w.in = bufio.NewReader(strings.NewReader("y\n"))
	check(t, w.finish(head))
	writes, err := os.ReadFile(filepath.Join(dir, "writes"))
	check(t, err)
	if string(writes) != "create\nadd\npush\nadd\n" {
		t.Fatalf("writes %s, output %s", writes, out.String())
	}
	check(t, os.WriteFile(filepath.Join(dir, "key"), []byte(p.public+"\tfalse\n"), 0600))
	if err = w.finish(head); err == nil || !strings.Contains(err.Error(), "write access") {
		t.Fatal("failed to report writer key", err)
	}
	writer := &syncPlan{title: "chomage-prod-write", public: "ssh-ed25519 writer", writer: true}
	w.syncPlan = writer
	w.in = bufio.NewReader(strings.NewReader("y\n"))
	check(t, w.register("team/prod", writer))
	found, err := keyStatus("team/prod", writer)
	check(t, err)
	if !found {
		t.Fatal("writer key missing")
	}
	check(t, os.WriteFile(filepath.Join(dir, "key"), []byte(writer.public+"\ttrue\n"), 0600))
	if _, err := keyStatus("team/prod", writer); err == nil {
		t.Fatal("accepted read-only writer")
	}

}

func TestReuseHostEntry(t *testing.T) {
	repo(t)
	home := os.Getenv("HOME")
	check(t, os.Mkdir(filepath.Join(home, ".ssh"), 0700))
	good, err := os.ReadFile(hostFile(t, "github.com"))
	check(t, err)
	other, err := os.ReadFile(hostFile(t, "example.org"))
	check(t, err)
	check(t, os.WriteFile(filepath.Join(home, ".ssh", "known_hosts"), append(other, good...), 0600))
	var out bytes.Buffer
	w := wizard{tty: os.Stdin, in: bufio.NewReader(strings.NewReader("y\n")), out: &out}
	const target = "ssh://git@github.com/team/prod.git"
	got, err := w.hostKeys(target)
	check(t, err)
	if !bytes.Equal(got, good) {
		t.Fatal("expected only the selected host")
	}
	if verifyHost(target, other) == nil {
		t.Fatal("accepted unrelated SSH host entry")
	}
}
