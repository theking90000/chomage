package delivery

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
)

func demo(t *testing.T) intent.Config {
	t.Helper()
	c, err := intent.Load("../../../examples/chomage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	c.GitOps = &intent.GitOps{Repository: "ssh://git@git.example.org/group/instance.git", Branch: "generated/applications", SyncNamespace: "sync", WorkloadNamespace: "applications"}
	m := c.Machines["beacon"]
	m.Hostname = "node-one"
	c.Machines["beacon"] = m
	c.Services = map[string]intent.Service{"welcome": {Kind: "http", Machine: "beacon", Message: "First"}}
	return c
}

func local(t *testing.T) repository {
	t.Helper()
	d := t.TempDir()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	r := repository{dir: d, remote: filepath.Join(d, "target.git"), ref: "refs/heads/generated/applications"}
	for _, args := range [][]string{{"init", "-b", "main"}, {"init", "--bare", r.remote}, {"config", "user.name", "Test Runner"}, {"config", "user.email", "runner@example.org"}} {
		if _, err := r.git(t.Context(), nil, args...); err != nil {
			t.Fatal(err)
		}
	}
	return r
}
func TestPublishLifecycle(t *testing.T) {
	c := demo(t)
	r := local(t)
	ctx := t.Context()
	deliver := func(changed bool) string {
		t.Helper()
		p, err := r.plan(ctx, c)
		if err != nil || p.changed != changed {
			t.Fatal("plan", p.changed, err)
		}
		id, err := r.publish(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	a := deliver(true)
	if b := deliver(false); b != a {
		t.Fatal("no-op produced a commit")
	}
	s := c.Services["welcome"]
	s.Message = "Second"
	c.Services["welcome"] = s
	stale, err := r.plan(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	b := deliver(true)
	if b == a {
		t.Fatal("application change ignored")
	}
	if _, err := r.publish(ctx, stale); err == nil {
		t.Fatal("stale plan was published")
	}
	if v, err := r.text(ctx, "rev-parse", b+"^"); err != nil || v != a {
		t.Fatal("non-fast-forward history")
	}
	delete(c.Services, "welcome")
	if _, err := r.plan(ctx, c); err == nil {
		t.Fatal("implicit removal")
	}
	c.RetireServices = []string{"welcome"}
	deliver(true)
	deliver(false)
	if v, err := r.text(ctx, "symbolic-ref", "HEAD"); err != nil || v != "refs/heads/main" {
		t.Fatal("source branch changed")
	}
}
func TestRepositoryCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := local(t).plan(ctx, demo(t)); err == nil {
		t.Fatal("cancelled plan accepted")
	}
}
