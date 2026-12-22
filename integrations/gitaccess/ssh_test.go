package gitaccess

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestPinned(t *testing.T) {
	for _, bad := range []string{"relative", "/home/name'\n", "/abs/../injection", "/bad/%h", "/bad/$HOME"} {
		if _, e := pinned(bad, "git-reader", true, false); e == nil {
			t.Fatal("invalid path accepted")
		}
	}
	if _, e := pinned("/good", "../../etc", false, false); e == nil {
		t.Fatal("invalid role")
	}
	t.Setenv("SSH_AUTH_SOCK", "avoid-ambient")
	t.Setenv("GIT_CONFIG_COUNT", "5")
	t.Setenv("GIT_SSH_COMMAND", "avoid-ambient")
	e, err := pinned("/clean profile", "git-reader", true, false)
	if err != nil {
		t.Fatal(err)
	}
	s := strings.Join(e, "\n")
	if strings.Contains(s, "avoid-ambient") || strings.Contains(s, "GIT_CONFIG_COUNT") || !strings.Contains(s, "StrictHostKeyChecking=yes") || !strings.Contains(s, "IdentityAgent=none") || !strings.Contains(s, "-i '/clean profile/git-reader'") {
		t.Fatal("unsafe SSH configuration")
	}
	if !strings.Contains(s, "-S '/clean profile/reader-%C'") {
		t.Fatal("reader connection must be scoped to the private profile and SSH destination")
	}
	signed, err := pinned("/private/tmp/session", "git-bootstrap", false, true)
	if err != nil || !strings.Contains(strings.Join(signed, "\n"), "-i '/private/tmp/session/git-bootstrap.pub'") || !strings.Contains(strings.Join(signed, "\n"), "IdentityAgent='/private/tmp/session/sign'") {
		t.Fatal("publisher must select the session socket")
	}
	for _, role := range []string{"git-reader", "git-bootstrap", "git-writer"} {
		env, err := pinned("/clean profile", role, role != "git-reader", false)
		if err != nil || strings.Contains(strings.Join(env, "\n"), "ControlMaster") {
			t.Fatalf("unexpected SSH reuse for %s", role)
		}
	}
}

func TestInterruptedRemoteRead(t *testing.T) {
	dir := t.TempDir()
	r := Remote{Directory: dir, Profile: Profile{Dir: dir}, URL: "ssh://git@git.example.org/group/demo.git"}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := r.Head(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation misreported as an SSH or URL problem", err)
	}
}
