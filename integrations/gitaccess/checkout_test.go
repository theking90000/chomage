package gitaccess

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
)

func demo(t *testing.T) intent.Config {
	t.Helper()
	c, err := intent.Load("../../examples/chomage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	c.GitOps = &intent.GitOps{Repository: "ssh://git@git.example.org/group/instance.git", Branch: "main", SyncNamespace: "sync", WorkloadNamespace: "applications"}
	m := c.Machines["beacon"]
	m.Hostname = "node-one"
	c.Machines["beacon"] = m
	c.Applications = map[string]intent.Application{"welcome": {Package: "http", Version: "1.0.0", Values: map[string]any{"machine": "beacon", "message": "First"}}}
	return c
}

func local(t *testing.T) (Checkout, intent.Config) {
	t.Helper()
	d := t.TempDir()
	t.Setenv("HOME", d)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	r := Checkout{dir: d}
	c := demo(t)
	files, err := intent.Split(c)
	if err != nil {
		t.Fatal(err)
	}
	for p, b := range files {
		path := filepath.Join(d, p)
		if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-b", "main"}, {"config", "user.name", "Test Runner"}, {"config", "user.email", "runner@example.org"}, {"remote", "add", "origin", c.GitOps.Repository}, {"add", "-A"}, {"commit", "-m", "Initial main"}} {
		if _, err = r.git(t.Context(), nil, args...); err != nil {
			t.Fatal(err)
		}
	}
	c.Layout = "files"
	r, err = OpenCheckout(t.Context(), d, c)
	if err != nil {
		t.Fatal(err)
	}
	return r, c
}

func TestMainOnly(t *testing.T) {
	r, c := local(t)
	ctx := t.Context()
	current := r.commit
	if next, err := r.Ahead(ctx, current); err != nil || next {
		t.Fatal("unexpected publication", err)
	}
	for _, bad := range []string{"", strings.Repeat("a", 40), "-bad"} {
		if _, err := r.Ahead(ctx, bad); err == nil {
			t.Fatal("unknown remote accepted")
		}
	}
	if _, err := r.text(ctx, "commit", "--allow-empty", "-m", "New main"); err != nil {
		t.Fatal(err)
	}
	if err := r.Clean(ctx, c); err == nil {
		t.Fatal("changed local commit")
	}
	next, err := OpenCheckout(ctx, r.dir, c)
	if err != nil {
		t.Fatal(err)
	}
	if ahead, err := next.Ahead(ctx, current); err != nil || !ahead {
		t.Fatal("fast-forward", err)
	}
	if _, err := r.Ahead(ctx, next.commit); err == nil {
		t.Fatal("stale main accepted")
	}
}

func TestRejectDriftInNativeSources(t *testing.T) {
	for _, path := range []string{"extra.yaml", "kustomization.yaml", "app-welcome.yaml", intent.RootFile} {
		t.Run(path, func(t *testing.T) {
			r, c := local(t)
			if err := os.WriteFile(filepath.Join(r.dir, path), []byte("changed"), 0600); err != nil {
				t.Fatal(err)
			}
			if r.Clean(t.Context(), c) == nil {
				t.Fatal("dirty tree accepted")
			}
		})
	}
}
func TestRejectBranchRedirectAndSymlink(t *testing.T) {
	for _, action := range []string{"branch", "url", "link"} {
		t.Run(action, func(t *testing.T) {
			r, c := local(t)
			run := func(args ...string) {
				if _, err := r.text(t.Context(), args...); err != nil {
					t.Fatal(err)
				}
			}
			switch action {
			case "branch":
				run("switch", "-c", "another")
			case "url":
				run("remote", "set-url", "--push", "origin", "ssh://git@git.example.org/group/other.git")
			case "link":
				if err := os.Symlink("cluster.yaml", filepath.Join(r.dir, "link.yaml")); err != nil {
					t.Fatal(err)
				}
				run("add", "link.yaml")
				run("commit", "-m", "Untrusted link")
			}
			if _, err := OpenCheckout(t.Context(), r.dir, c); err == nil {
				t.Fatal("unsafe origin or local tree")
			}
		})
	}
}
func TestRepositoryCancellation(t *testing.T) {
	r, c := local(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := r.Clean(ctx, c); err == nil {
		t.Fatal("cancelled plan accepted")
	}
}
