package scaffold

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/theking90000/chomage/distribution"
	"github.com/theking90000/chomage/infrastructure/bootstrap/internal/review"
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
socket=''
while [ "$#" -gt 2 ]; do
  case "$1" in
    -i)
      test -s "$2"
      test "$(stat -c %a "$2" 2>/dev/null || stat -f %Lp "$2")" = 600
      key=$2
      role=$(basename "$key" .pub)
      shift 2 ;;
    -o)
      case "$2" in IdentityAgent=*) socket=${2#IdentityAgent=} ;; esac
      shift 2 ;;
    -F|-p) shift 2 ;;
    *) exit 70 ;;
  esac
done
test -S "$socket"
test "$key" = "$(dirname "$socket")/$role.pub"
SSH_AUTH_SOCK="$socket" ssh-add -T "$key"
test "$1" = git@forge.example.org || test "$1" = git@github.com
printf '%s %s\n' "$role" "$2" >> "$HOME/traffic"
case "$role:$2" in
  "git-reader:git-upload-pack '/team/lab.git'") exec git-upload-pack "$HOME/server.git" ;;
  "git-bootstrap:git-receive-pack '/team/lab.git'") exec git-receive-pack "$HOME/server.git" ;;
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
	args := []string{f.dir, "--repository", "ssh://git@forge.example.org:2222/team/lab.git", "--git-host-key", strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))}
	return f, args
}

func TestGitHubDeployKeyOptIn(t *testing.T) {
	for _, answer := range []string{"n", "y"} {
		t.Run(answer, func(t *testing.T) {
			f, _ := dedicatedRemote(t)
			script := `#!/bin/sh
set -eu
case "$*" in
 "repo view https://github.com/team/lab "*) echo '{"nameWithOwner":"team/lab","isEmpty":true,"isPrivate":true}' ;;
 *"--paginate --slurp") echo '[[]]' ;;
 *"--method POST "*)
  printf '%s %s\n' "$8" "${12}" >> "$HOME/registered"
  key=${10#key=}
  test "${key%% *}" = ssh-ed25519
  printf '{"key":"%s","read_only":%s}\n' "$key" "${12#read_only=}" ;;
 *) exit 1 ;;
esac
`
			if err := os.WriteFile(filepath.Join(f.root, "gh"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			if err := f.run(t, "y\n"+answer+"\n", f.dir, "--repository", httpsRepo); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(f.diagnostics.String(), "Use gh to register deploy keys on github.com/team/lab") {
				t.Fatal("missing explicit consent")
			}
			want := "title=Chomage git-reader read_only=true\ntitle=Chomage git-bootstrap read_only=false\n"
			if distribution.Includes("editor") {
				want += "title=Chomage git-writer read_only=false\n"
			} else if strings.Contains(f.diagnostics.String(), "git-writer") {
				t.Fatal("asked to authorize an inactive writer")
			}
			got, err := os.ReadFile(filepath.Join(f.root, "registered"))
			if answer == "n" {
				if !os.IsNotExist(err) {
					t.Fatal("unexpected key registration")
				}
			} else if err != nil || string(got) != want {
				t.Fatal("unexpected deploy keys", err)
			}
		})
	}
}

func TestFirstPushWithDedicatedSSHKeys(t *testing.T) {
	for _, resume := range []bool{false, true} {
		t.Run(map[bool]string{true: "resume", false: "initial"}[resume], func(t *testing.T) {
			f, args := dedicatedRemote(t)
			mode := "--push"
			if resume {
				mode = "--no-push"
			}
			if err := Initialize(t.Context(), append(args, mode), strings.NewReader("y\n"), &f.out, &f.diagnostics); err != nil {
				t.Fatal(err)
			}
			public, err := os.ReadFile(filepath.Join(f.dir, "keys.yaml"))
			if err != nil || !bytes.Contains(public, []byte("kind: Key")) || privateMarker(public) {
				t.Fatal("missing protected enrollment keys")
			}
			if resume {
				if _, err := os.Stat(filepath.Join(f.root, "traffic")); !os.IsNotExist(err) {
					t.Fatal("early network access")
				}
				t.Chdir(f.dir)
				f.out.Reset()
				if err := f.run(t, "\n", "--resume"); !errors.Is(err, review.ErrDeclined) {
					t.Fatal("resumed without permission", err)
				}
				f.reviewed(t, "Push main to "+args[2]+"?")
				before, err := os.ReadFile(filepath.Join(f.root, "traffic"))
				if err != nil || bytes.Contains(before, []byte("receive-pack")) || git(t, f.remote, "for-each-ref") != "" {
					t.Fatal("a refused publication contacted a writer")
				}
				f.out.Reset()
				if err := f.run(t, "yes\n", "--resume"); err != nil {
					t.Fatal(err)
				}
				f.reviewed(t, "Push main to "+args[2]+"?")
			}
			head := git(t, f.dir, "rev-parse", "HEAD")
			if git(t, f.remote, "rev-parse", "main") != head || git(t, f.dir, "rev-parse", "@{upstream}") != head {
				t.Fatal("remote verification")
			}
			traffic, err := os.ReadFile(filepath.Join(f.root, "traffic"))
			if err != nil {
				t.Fatal(err)
			}
			for _, expected := range []string{"git-reader git-upload-pack", "git-bootstrap git-receive-pack"} {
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

func TestManagedReviewCoversPublicationOnce(t *testing.T) {
	f, args := dedicatedRemote(t)
	if err := f.run(t, "y\n", append(args, "--name", "workshop")...); err != nil {
		t.Fatal(err)
	}
	notes := f.reviewed(t, "Commit and push main to "+args[2]+"?")
	instructions, _, _ := strings.Cut(notes, "[y/N]")
	if strings.Count(instructions, "ssh-ed25519 ") != len(expectedSSHKeys()) || !strings.Contains(instructions, "Register the public Git keys") ||
		f.diagnostics.Len() != 0 || git(t, f.remote, "rev-parse", "main") != git(t, f.dir, "rev-parse", "HEAD") {
		t.Fatal("missing registration instructions or unexpected additional question")
	}
	t.Chdir(f.dir)
	f.out.Reset()
	if err := f.run(t, "", "--resume"); err != nil {
		t.Fatal(err)
	}
	traffic, err := os.ReadFile(filepath.Join(f.root, "traffic"))
	if err != nil || bytes.Count(traffic, []byte("git-bootstrap git-receive-pack")) != 1 ||
		strings.Contains(f.out.String(), "[y/N]") || strings.Contains(f.out.String(), "diff --git") {
		t.Fatal("reviewed or resent an already published commit")
	}
}
func TestResumeNeverPublishesAnEditedTemplate(t *testing.T) {
	f, args := dedicatedRemote(t)
	if err := Initialize(t.Context(), append(args, "--no-push"), strings.NewReader("y\n"), &f.out, &f.diagnostics); err != nil {
		t.Fatal(err)
	}
	t.Chdir(f.dir)
	if err := os.WriteFile("README.md", []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	git(t, f.dir, "add", "README.md")
	git(t, f.dir, "commit", "-m", "Changed the initial documentation", "--quiet")
	if err := Initialize(t.Context(), []string{"--resume"}, strings.NewReader("yes\n"), &f.out, &f.diagnostics); err == nil {
		t.Fatal("unexpected publication")
	}
	if _, err := os.Stat(filepath.Join(f.root, "traffic")); !os.IsNotExist(err) {
		t.Fatal("sent a remote request")
	}
}
