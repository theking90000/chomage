package gitaccess

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestPinned(t *testing.T) {
	for _, bad := range []string{"relative", "/home/name'\n", "/abs/../injection", "/bad/%h", "/bad/$HOME"} {
		if _, e := Pinned(bad, "git-reader"); e == nil {
			t.Fatal("invalid path accepted")
		}
	}
	if _, e := Pinned("/good", "../../etc"); e == nil {
		t.Fatal("invalid role")
	}
	t.Setenv("SSH_AUTH_SOCK", "avoid-ambient")
	t.Setenv("GIT_CONFIG_COUNT", "5")
	t.Setenv("GIT_SSH_COMMAND", "avoid-ambient")
	e, err := Pinned("/clean profile", "git-reader")
	if err != nil {
		t.Fatal(err)
	}
	s := strings.Join(e, "\n")
	if strings.Contains(s, "avoid-ambient") || strings.Contains(s, "GIT_CONFIG_COUNT") || !strings.Contains(s, "StrictHostKeyChecking=yes") || !strings.Contains(s, "IdentityAgent=none") || !strings.Contains(s, "-i '/clean profile/git-reader'") {
		t.Fatal("unsafe SSH configuration")
	}
}

func TestInterruptedRemoteRead(t *testing.T) {
	dir := t.TempDir()
	r := Remote{Directory: dir, Profile: dir, URL: "ssh://git@git.example.org/group/demo.git"}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := r.Head(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation misreported as an SSH or URL problem", err)
	}
}
