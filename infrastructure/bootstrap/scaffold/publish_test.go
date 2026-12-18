package scaffold

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func dedicatedRemote(t *testing.T) (*fixture, []string) {
	t.Helper()
	f := fresh(t)
	t.Setenv("CHOMAGE_RECOVERY_IDENTITY", "")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(f.root, "config"))
	// Keep Git's real packet protocol and replace only the network transport.
	// The local server never receives a password or a private key.
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", f.root+":"+strings.Replace(os.Getenv("PATH"), f.root+":", "", 1))
	if real != filepath.Join(f.root, "git") {
		t.Fatal("missing test harness")
	}
	// Use real Git with an isolated ssh stub in place of the older file wrapper.
	if err = os.Rename(real, real+".unused"); err != nil {
		t.Fatal(err)
	}
	git(t, f.root, "init", "--bare", "-b", "main", f.remote)
	script := `#!/bin/sh
set -eu
role=''
while [ "$#" -gt 2 ]; do
  case "$1" in
    -i) role=$(basename "$2"); shift 2 ;;
    -o|-F|-p) shift 2 ;;
    *) exit 70 ;;
  esac
done
test "$1" = git@forge.example.org
printf '%s %s\n' "$role" "$2" >> "$HOME/traffic"
case "$role:$2" in
  "flux:git-upload-pack '/team/lab.git'") exec git-upload-pack "$HOME/server.git" ;;
  "git-writer:git-receive-pack '/team/lab.git'"|"dashboard-writer:git-receive-pack '/team/lab.git'") exec git-receive-pack "$HOME/server.git" ;;
  *) exit 71 ;;
esac
`
	if err = os.WriteFile(filepath.Join(f.root, "ssh"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	args := []string{f.dir, "--repository", "ssh://git@forge.example.org:2222/team/lab.git", "--recovery", "key", "--git-host-key", strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))), "--dashboard-writer"}
	return f, args
}

func TestFirstPushWithDedicatedSSHKeys(t *testing.T) {
	for _, resume := range []bool{false, true} {
		t.Run(map[bool]string{true: "resume", false: "initial"}[resume], func(t *testing.T) {
			f, args := dedicatedRemote(t)
			mode := "--push"
			if resume {
				mode = "--no-push"
			}
			if err := Initialize(t.Context(), append(args, mode, "--non-interactive"), strings.NewReader(""), &f.out, &f.diagnostics); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(f.root, "config", "chomage", "workshop")
			for _, role := range []string{"ssh", "git-writer", "flux", "dashboard-writer"} {
				public, err := os.ReadFile(filepath.Join(dir, role+".pub"))
				if err != nil || !bytes.Contains(f.out.Bytes(), public) {
					t.Fatal("public key display", role)
				}
			}
			if resume {
				if _, err := os.Stat(filepath.Join(f.root, "traffic")); !os.IsNotExist(err) {
					t.Fatal("early network access")
				}
				t.Chdir(f.dir)
				if err := Initialize(t.Context(), []string{"--resume"}, strings.NewReader("yes\n"), &f.out, &f.diagnostics); err != nil {
					t.Fatal(err)
				}
			}
			head := git(t, f.dir, "rev-parse", "HEAD")
			if git(t, f.remote, "rev-parse", "main") != head || git(t, f.dir, "rev-parse", "@{upstream}") != head {
				t.Fatal("remote verification")
			}
			traffic, err := os.ReadFile(filepath.Join(f.root, "traffic"))
			if err != nil {
				t.Fatal(err)
			}
			for _, expected := range []string{"flux git-upload-pack", "git-writer git-receive-pack", "dashboard-writer git-receive-pack"} {
				if !bytes.Contains(traffic, []byte(expected)) {
					t.Fatal("missing role", expected)
				}
			}
			if privateMarker(f.out.Bytes()) || privateMarker(f.diagnostics.Bytes()) {
				t.Fatal("leaked credential")
			}
		})
	}
}
func TestResumeNeverPublishesAnEditedTemplate(t *testing.T) {
	f, args := dedicatedRemote(t)
	if err := Initialize(t.Context(), append(args, "--non-interactive", "--no-push"), strings.NewReader(""), &f.out, &f.diagnostics); err != nil {
		t.Fatal(err)
	}
	t.Chdir(f.dir)
	if err := os.WriteFile("README.md", []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	git(t, f.dir, "commit", "-am", "Changed the initial documentation", "--quiet")
	if err := Initialize(t.Context(), []string{"--resume"}, strings.NewReader("yes\n"), &f.out, &f.diagnostics); err == nil {
		t.Fatal("unexpected publication")
	}
	if _, err := os.Stat(filepath.Join(f.root, "traffic")); !os.IsNotExist(err) {
		t.Fatal("sent a remote request")
	}
}
