package gitaccess

import (
	"bytes"
	"maps"
	"os/exec"
	"testing"
)

// Stage a move and a second file change atomically, without touching the
// branch or a worktree. Exercise the same plumbing as a shallow SSH fetch.
func TestBarePrepare(t *testing.T) {
	source, c := local(t)
	ctx := t.Context()
	repo := Checkout{dir: t.TempDir(), bare: true}
	gitText(t, repo, "init", "--bare", "--template=")
	cmd := exec.CommandContext(ctx, "git", "fetch", "--depth=1", source.dir, "refs/heads/main:refs/editor/base")
	cmd.Dir = repo.dir
	cmd.Env = []string{"GIT_ALLOW_PROTOCOL=file", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1"}
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	repo.commit = gitText(t, repo, "rev-parse", "refs/editor/base")
	tracked, err := repo.tree(ctx, repo.commit)
	if err != nil {
		t.Fatal(err)
	}
	files, err := repo.readBlobs(ctx, tracked)
	if err != nil {
		t.Fatal(err)
	}
	b := Bare{repo: repo, remote: Remote{URL: c.GitOps.Repository}, files: files, tracked: tracked, cluster: c.Cluster.Name}
	next := b.Files()
	next["nested/a, b.yaml"] = next["app-welcome.yaml"]
	delete(next, "app-welcome.yaml")
	next["cluster.yaml"] = append([]byte("# reviewed\n"), next["cluster.yaml"]...)
	patch, err := b.Prepare(ctx, next)
	if err != nil || len(patch) == 0 {
		t.Fatal("missing transaction", err)
	}
	result, err := repo.tree(ctx, b.tree)
	if err != nil {
		t.Fatal(err)
	}
	got, err := repo.readBlobs(ctx, result)
	if err != nil || !maps.EqualFunc(got, next, bytes.Equal) {
		t.Fatal("candidate tree differs from proposal", err)
	}
	if patch, err = b.Prepare(ctx, b.Files()); err != nil || len(patch) != 0 {
		t.Fatal("unexpected diff", err)
	}
	delete(next, "cluster.yaml")
	if _, err = b.Prepare(ctx, next); err == nil || b.tree != "" {
		t.Fatal("invalid draft retained publishable tree")
	}
}
