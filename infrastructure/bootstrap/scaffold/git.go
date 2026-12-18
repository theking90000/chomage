package scaffold

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/gitaccess"
)

// A fresh checkout has no history or staged files. Keep Git operations local
// unless publication has been explicitly selected.
type gitRepo struct {
	dir       string
	commitEnv []string
}

var objectID = regexp.MustCompile(`^([a-f0-9]{40}|[a-f0-9]{64})$`)

func gitEnv() []string {
	var env []string
	for _, item := range os.Environ() {
		k, _, _ := strings.Cut(item, "=")
		if strings.HasPrefix(k, "GIT_") && !slices.Contains([]string{"GIT_CONFIG_GLOBAL", "GIT_CONFIG_NOSYSTEM", "GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL"}, k) {
			continue
		}
		env = append(env, item)
	}
	return append(env, "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_REPLACE_OBJECTS=1")
}

func (g gitRepo) run(ctx context.Context, in []byte, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	options := []string{"-c", "core.fsmonitor=false", "-c", "http.followRedirects=false"}
	env := gitEnv()
	switch args[0] {
	case "var", "commit-tree":
		// Avoid guessing an operator's identity from the workstation.
		options = append(options, "-c", "user.useConfigOnly=true")
		fallthrough
	case "update-ref":
		env = append(env, g.commitEnv...)
	}
	cmd := exec.CommandContext(ctx, "git", append(options, args...)...)
	cmd.Env = env
	cmd.Dir = g.dir
	cmd.Stdin = bytes.NewReader(in)
	cmd.WaitDelay = time.Second
	b, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("git %s failed, check Git configuration, permissions and repository access", args[0])
	}
	return strings.TrimSuffix(string(b), "\n"), nil
}

func (g gitRepo) read(ctx context.Context, args ...string) (string, error) {
	return g.run(ctx, nil, args...)
}

func (g gitRepo) origin(ctx context.Context) (string, error) {
	list, err := g.read(ctx, "remote")
	if err != nil || list == "" {
		return "", err
	}
	if list != "origin" {
		return "", errors.New("only a single origin is supported for a fresh clone")
	}
	raw, err := g.read(ctx, "config", "--local", "--get-all", "remote.origin.url")
	if err != nil || raw == "" {
		return "", errors.New("unable to read the clone origin")
	}
	if _, err = sshURL(raw); err != nil {
		return "", err
	}
	for _, args := range [][]string{{"remote", "get-url", "--all", "origin"}, {"remote", "get-url", "--all", "--push", "origin"}} {
		actual, err := g.read(ctx, args...)
		if err != nil || actual != raw {
			return "", errors.New("refusing a redirected or multiple Git origin")
		}
	}
	return raw, nil
}

func (g gitRepo) inspectEmpty(ctx context.Context) (string, error) {
	expected, err := filepath.EvalSymlinks(g.dir)
	if err != nil {
		return "", errors.New("cannot establish the checkout location")
	}
	root, err := g.read(ctx, "rev-parse", "--show-toplevel")
	if err != nil || root != expected {
		return "", errors.New("expected a dedicated empty Git checkout")
	}
	head, err := g.read(ctx, "symbolic-ref", "-q", "HEAD")
	if err != nil || !strings.HasPrefix(head, "refs/heads/") {
		return "", errors.New("cannot initialize a detached checkout")
	}
	for _, args := range [][]string{{"for-each-ref", "--format=%(refname)"}, {"ls-files", "--stage", "-z"}} {
		text, err := g.read(ctx, args...)
		if err != nil || text != "" {
			return "", errors.New("refusing to initialize a repository with Git history or staged files")
		}
	}
	for _, state := range []string{"index.lock", "HEAD.lock", "refs/heads/main.lock", "MERGE_HEAD", "REVERT_HEAD", "CHERRY_PICK_HEAD", "rebase-merge", "rebase-apply", "sequencer", "commondir"} {
		if _, err := os.Lstat(filepath.Join(g.dir, ".git", state)); !errors.Is(err, os.ErrNotExist) {
			return "", errors.New("unsafe or busy Git checkout")
		}
	}
	return g.origin(ctx)
}

func (g gitRepo) verifyEmptyRemote(ctx context.Context, url string) error {
	origin, err := g.origin(ctx)
	if err != nil || origin != url || url == "" {
		return errors.New("origin changed, publication cancelled")
	}
	refs, err := g.read(ctx, "ls-remote", "origin")
	if err != nil {
		return err
	}
	if refs != "" {
		return errors.New("remote repository already contains references, no push attempted")
	}
	return nil
}

func (g gitRepo) hasIdentity(ctx context.Context, role string) bool {
	// Git rejects a blank name but can return "Name <> <timestamp>".
	ident, err := g.read(ctx, "var", role+"IDENT")
	name, rest, _ := strings.Cut(ident, " <")
	email, _, ok := strings.Cut(rest, "> ")
	return err == nil && ok && strings.TrimSpace(name) != "" && strings.TrimSpace(email) != ""
}

func (g *gitRepo) prepare(ctx context.Context, cloned bool, origin, requested string, push bool) error {
	if !cloned {
		if _, err := g.read(ctx, "init", "--quiet", "--initial-branch=main"); err != nil {
			return err
		}
	}
	actual, err := g.inspectEmpty(ctx)
	if err != nil {
		return err
	}
	if actual != origin {
		return errors.New("origin changed during initialization")
	}
	// Preserve each complete Git identity independently. Overrides are
	// confined to child processes for this initial commit and its reflog.
	for _, role := range []string{"GIT_AUTHOR_", "GIT_COMMITTER_"} {
		if g.hasIdentity(ctx, role) {
			continue
		}
		g.commitEnv = append(g.commitEnv, role+"NAME=Chomage bootstrap", role+"EMAIL=bootstrap@chomage.invalid")
		if !g.hasIdentity(ctx, role) {
			return errors.New("cannot establish the initial Git commit identity")
		}
	}
	if origin == "" && requested != "" {
		if _, err = g.read(ctx, "remote", "add", "origin", requested); err != nil {
			return err
		}
		if actual, err = g.origin(ctx); err != nil || actual != requested {
			return errors.New("origin did not match the requested destination")
		}
	}
	if push {
		if err = g.verifyEmptyRemote(ctx, requested); err != nil {
			return err
		}
	}
	// Configure the destination even when the operator explicitly wants a
	// local-only commit. An empty origin lacks a tracking ref, so "git
	// branch --set-upstream-to" cannot be used until after the first push.
	if requested != "" {
		for _, setting := range [][2]string{{"branch.main.remote", "origin"}, {"branch.main.merge", "refs/heads/main"}} {
			if _, err := g.read(ctx, "config", "--local", "--replace-all", setting[0], setting[1]); err != nil {
				return errors.New("cannot configure main to track origin/main")
			}
		}
	}
	if _, err = g.read(ctx, "symbolic-ref", "HEAD", "refs/heads/main"); err != nil {
		return err
	}
	return nil
}

// preview stores only generated public resources and ciphertext in a
// temporary object database. Even a declined review leaves an existing
// clone's objects, branch, configuration and index untouched.
func (g gitRepo) preview(ctx context.Context, cloned bool, files intent.Files) (string, []byte, error) {
	dir, err := os.MkdirTemp("", "chomage-init-")
	if err != nil {
		return "", nil, errors.New("cannot create a temporary Git repository for review")
	}
	defer os.RemoveAll(dir)
	args := []string{"init", "--quiet", "--bare", "--template=", "--initial-branch=main"}
	if cloned {
		format, err := g.read(ctx, "rev-parse", "--show-object-format")
		if err != nil || format != "sha1" && format != "sha256" {
			return "", nil, errors.New("cannot establish the Git object format")
		}
		args = append(args, "--object-format="+format)
	}
	temp := gitRepo{dir: dir}
	if _, err := temp.read(ctx, args...); err != nil {
		return "", nil, err
	}
	tree, _, err := temp.initialTree(ctx, files)
	if err != nil {
		return "", nil, err
	}
	patch, err := gitaccess.Diff(ctx, dir, "", tree)
	return tree, patch, err
}

func (g gitRepo) initialTree(ctx context.Context, files intent.Files) (string, string, error) {
	var listing strings.Builder
	for _, path := range files.Names() {
		id, err := g.run(ctx, files[path], "hash-object", "-w", "--no-filters", "--stdin")
		if err != nil || !objectID.MatchString(id) {
			return "", "", errors.New("failed to store a generated Git blob")
		}
		fmt.Fprintf(&listing, "100644 blob %s\t%s\n", id, path)
	}
	tree, err := g.run(ctx, []byte(listing.String()), "mktree")
	if err != nil || !objectID.MatchString(tree) {
		return "", "", errors.New("cannot create the initial tree")
	}
	return tree, listing.String(), nil
}

// Commit only the exact approved tree. The index is populated separately
// and may not introduce an unrelated staged file into the commit.
func (g gitRepo) commit(ctx context.Context, repository string, files intent.Files, reviewed string) (string, error) {
	origin, err := g.inspectEmpty(ctx)
	if err != nil {
		return "", err
	}
	if origin != repository {
		return "", errors.New("origin changed during initialization, no commit attempted")
	}
	tree, listing, err := g.initialTree(ctx, files)
	if err != nil {
		return "", err
	}
	if reviewed != "" && tree != reviewed {
		return "", errors.New("initial tree changed after review")
	}
	if _, err := g.run(ctx, []byte(listing), "update-index", "--index-info"); err != nil {
		return "", err
	}
	actual, err := g.read(ctx, "write-tree")
	if err != nil || actual != tree {
		return "", errors.New("unexpected files in the initial tree, no commit or push attempted")
	}
	head, err := g.read(ctx, "symbolic-ref", "HEAD")
	if err != nil || head != "refs/heads/main" {
		return "", errors.New("source branch changed during initialization")
	}
	oid, err := g.read(ctx, "commit-tree", tree, "-m", "Initialize Chomage instance")
	if err != nil || !objectID.MatchString(oid) {
		return "", errors.New("could not create initial commit, check Git identity")
	}
	// Empty old value requires the ref to be absent, even if a concurrent
	// initializer has created a branch since the preflight checks.
	if _, err = g.read(ctx, "update-ref", "--no-deref", "refs/heads/main", oid, ""); err != nil {
		return "", err
	}
	return oid, nil
}

func (g gitRepo) publish(ctx context.Context, url, oid string) error {
	if err := g.verifyEmptyRemote(ctx, url); err != nil {
		return err
	}
	// Publish only the validated commit, even if HEAD changed concurrently.
	if _, err := g.read(ctx, "push", "--porcelain", "--no-follow-tags", "--recurse-submodules=no", "origin", oid+":refs/heads/main"); err != nil {
		return errors.New("initial push unconfirmed, preserve the local commit and verify remote main before retrying")
	}
	ref, err := g.read(ctx, "ls-remote", "--heads", "origin", "refs/heads/main")
	if err != nil || ref != oid+"\trefs/heads/main" {
		return errors.New("unable to verify published main, inspect the remote before retrying")
	}
	if _, err = g.read(ctx, "branch", "--set-upstream-to=origin/main", "main"); err != nil {
		return errors.New("verified the push, but could not configure main to track origin/main")
	}
	return nil
}
