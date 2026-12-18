package gitaccess

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/theking90000/chomage/configuration/intent"
)

// Checkpoint records a complete set of instance YAML on local main. Publishing
// and verifying the resulting revision are separate operations.
func (r Checkout) Checkpoint(ctx context.Context, current intent.Config, next intent.Files, message string) (Checkout, error) {
	if err := ctx.Err(); err != nil {
		return Checkout{}, err
	}
	if !gitOID.MatchString(r.commit) || r.dir == "" || strings.TrimSpace(message) == "" ||
		!utf8.ValidString(message) || strings.ContainsRune(message, 0) {
		return Checkout{}, errors.New("expected an open checkout and a checkpoint message")
	}
	target, err := next.Draft()
	if err != nil || target.Cluster.Name != current.Cluster.Name || target.GitOps == nil ||
		current.GitOps == nil || target.GitOps.Repository != current.GitOps.Repository {
		return Checkout{}, errors.New("checkpoint must be a valid draft for the same cluster and repository")
	}
	verify := func() error {
		base, err := OpenCheckout(ctx, r.dir, current)
		if err != nil {
			return err
		}
		if base != r {
			return errors.New("local main changed, rerun bootstrap")
		}
		return nil
	}
	if err := verify(); err != nil {
		return Checkout{}, err
	}
	candidate, err := r.candidate(ctx, next, message)
	if err != nil {
		return Checkout{}, err
	}
	if err := verify(); err != nil {
		return Checkout{}, err
	}
	if err := ctx.Err(); err != nil {
		return Checkout{}, err
	}
	if candidate == r.commit {
		return r, nil
	}
	// Once Git starts updating the worktree, finish and verify it even if the
	// caller cancels. Never reset, stash or discard a concurrent local edit.
	finish := context.WithoutCancel(ctx)
	if _, err := r.git(finish, nil, "merge", "--ff-only", "--no-autostash", "--no-overwrite-ignore",
		"--no-gpg-sign", "--no-edit", "--no-stat", candidate); err != nil {
		return Checkout{}, err
	}
	installed, err := OpenCheckout(finish, r.dir, target)
	if err != nil || installed.commit != candidate {
		return Checkout{}, errors.New("cannot verify checkpoint, inspect main and local changes before retrying")
	}
	return installed, nil
}

// candidate creates only private index entries and Git objects. Keep the
// original tree as the baseline, including any README byte for byte.
func (r Checkout) candidate(ctx context.Context, next intent.Files, message string) (string, error) {
	expected, err := r.tree(ctx, r.commit)
	if err != nil {
		return "", err
	}
	for name := range expected {
		if name != "README.md" && next[name] == nil {
			return "", errors.New("a checkpoint cannot remove tracked resources")
		}
	}
	meta, err := r.text(ctx, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(meta, "chomage-checkpoint-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	index := filepath.Join(dir, "index")
	object := func(in []byte, args ...string) (string, error) {
		b, err := r.gitIndex(ctx, index, in, args...)
		if err != nil {
			return "", err
		}
		oid := strings.TrimSpace(string(b))
		if !gitOID.MatchString(oid) {
			return "", errors.New("invalid Git object identifier")
		}
		return oid, nil
	}
	if _, err := r.gitIndex(ctx, index, nil, "read-tree", r.commit); err != nil {
		return "", err
	}
	var updates bytes.Buffer
	for _, name := range next.Names() {
		oid, err := object(next[name], "hash-object", "-w", "--no-filters", "--stdin")
		if err != nil {
			return "", err
		}
		if oid != expected[name] {
			fmt.Fprintf(&updates, "100644 %s\t%s\x00", oid, name)
			expected[name] = oid
		}
	}
	if updates.Len() == 0 {
		return r.commit, nil
	}
	if _, err := r.gitIndex(ctx, index, updates.Bytes(), "update-index", "--add", "-z", "--index-info"); err != nil {
		return "", err
	}
	tree, err := object(nil, "write-tree")
	if err != nil {
		return "", err
	}
	actual, err := r.tree(ctx, tree)
	if err != nil || !maps.Equal(actual, expected) {
		return "", errors.New("checkpoint would replace or omit a tracked file")
	}
	return object([]byte(strings.TrimRight(message, "\n")+"\n"), "commit-tree", tree, "-p", r.commit, "--no-gpg-sign", "-F", "-")
}

// ResumePublication handles a previous push whose acknowledgement was
// lost before Track ran. The caller has just read remote main independently.
// Advance only a direct tracking ref on the same history, never local main.
func (r Checkout) ResumePublication(ctx context.Context, remote string) (bool, error) {
	ahead, err := r.Ahead(ctx, remote)
	if err != nil {
		return false, err
	}
	old, err := r.text(ctx, "for-each-ref", "--format=%(objectname) %(symref)", "refs/remotes/origin/main")
	if err != nil {
		return false, err
	}
	if old == remote {
		return ahead, nil
	}
	published := r
	published.commit = remote
	if old != "" {
		if _, err = published.Ahead(ctx, old); err != nil {
			return false, errors.New("origin/main is outside the verified remote history, inspect it before continuing")
		}
	}
	return ahead, published.Track(ctx, old)
}

// Track records an independently verified publication without fetching. A
// concurrent fetch must never be overwritten by a stale observation.
func (r Checkout) Track(ctx context.Context, previous string) error {
	if r.dir == "" || !gitOID.MatchString(r.commit) || previous != "" &&
		(!gitOID.MatchString(previous) || len(previous) != len(r.commit)) {
		return errors.New("invalid published revision")
	}
	const ref = "refs/remotes/origin/main"
	read := func() (string, error) {
		return r.text(ctx, "for-each-ref", "--format=%(objectname) %(symref)", ref)
	}
	old, err := read()
	if err != nil || old == r.commit {
		return err
	}
	if old == "" {
		// for-each-ref omits dangling symbolic refs. They are not absent.
		if _, e := r.text(ctx, "symbolic-ref", "--quiet", ref); e == nil {
			return errors.New("origin/main must be a direct tracking ref")
		}
		old = strings.Repeat("0", len(r.commit))
	} else if old != previous {
		return errors.New("origin/main changed locally, verify it before retrying")
	}
	if _, err := r.git(ctx, nil, "update-ref", "--no-deref", ref, r.commit, old); err != nil {
		if now, e := read(); e == nil && now == r.commit {
			return nil
		}
		return err
	}
	return nil
}
