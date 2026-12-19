package github

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fakeGH(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "calls")
	t.Setenv("CHOMAGE_PASSPHRASE", "synthetic")
	t.Setenv("CALLS", path)
	t.Setenv("PATH", dir)
	script := "#!/bin/sh\nset -eu\ntest -z \"${CHOMAGE_PASSPHRASE:-}\"\necho \"$*\" >> \"$CALLS\"\n" + body
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRegister(t *testing.T) {
	for _, url := range []string{"ssh://git@github.com.example/team/lab.git", "ssh://git@github.com:2022/team/lab", "ssh://git@github.com/a/b/c"} {
		if Repository(url) != "" {
			t.Fatal("unexpected GitHub target")
		}
	}
	repo := Repository("ssh://git@github.com/team/lab.git")
	keys := map[string]string{"git-reader": "ssh-ed25519 read", "git-bootstrap": "ssh-ed25519 cli", "git-writer": "ssh-ed25519 write"}
	calls := fakeGH(t, `case "$*" in
 "repo view https://github.com/team/lab --json "*) echo '{"nameWithOwner":"team/lab","isEmpty":true,"isPrivate":true}' ;;
 "api --hostname github.com repos/team/lab/keys --paginate --slurp") echo "$KEYS" ;;
 *"title=Chomage git-bootstrap -f key=ssh-ed25519 cli -F read_only=false") echo '{"key":"ssh-ed25519 cli","read_only":false}' ;;
 *"title=Chomage git-writer -f key=ssh-ed25519 write -F read_only=false") echo '{"key":"ssh-ed25519 write","read_only":false}' ;;
 *) exit 1 ;;
esac`)
	t.Setenv("KEYS", `[[{"key":"ssh-ed25519 read","read_only":false}]]`)
	if err := Register(t.Context(), repo, keys); err == nil {
		t.Fatal("accepted writable reader")
	}
	t.Setenv("KEYS", `[[{"key":"ssh-ed25519 read","read_only":true}]]`)
	if err := Register(t.Context(), repo, keys); err != nil {
		t.Fatal(err)
	}
	out, err := os.ReadFile(calls)
	if err != nil || strings.Count(string(out), "--method POST") != 2 {
		t.Fatal("unexpected deploy key changes")
	}
}

func TestBroadSessionNeverExported(t *testing.T) {
	calls := fakeGH(t, `printf 'HTTP/2.0 200 OK\r\nX-OAuth-Scopes: read:packages, repo\r\n\r\n{"login":"alice"}'`)
	user, token, err := PullAccount(t.Context())
	out, _ := os.ReadFile(calls)
	if err != nil || user != "alice" || token != nil || strings.Contains(string(out), "auth token") {
		t.Fatal("did not isolate privileged account", err)
	}
}
