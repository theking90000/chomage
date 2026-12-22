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

	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
)

// Commit reviews one complete change from main to next. Original is the
// exact workspace read by the caller, including any manual additions,
// moves or deletions. Generated changes cannot remove a file from it.
func (r Checkout) Commit(ctx context.Context, current instance.Config, original, next resources.Files, message string, review func(context.Context, []byte) error) (Checkout, error) {
	if err := ctx.Err(); err != nil {
		return Checkout{}, err
	}
	if !gitOID.MatchString(r.commit) || r.dir == "" || !validMessage(message) {
		return Checkout{}, errors.New("expected an open checkout and a commit message")
	}
	target, err := instance.Draft(next)
	if err != nil || target.Cluster.Name != current.Cluster.Name || target.GitOps == nil || current.GitOps == nil || target.GitOps.Repository != current.GitOps.Repository {
		return Checkout{}, errors.New("the proposed change must be a valid draft for the same cluster and repository")
	}
	for name := range original {
		if next[name] == nil {
			return Checkout{}, errors.New("a generated change cannot remove an existing resource file")
		}
	}
	approved := fingerprint(next)
	verify := func() error {
		if r.files != fingerprint(original) || approved != fingerprint(next) {
			return errors.New("source or proposed files changed, rerun bootstrap")
		}
		return r.verify(ctx, current, next)
	}
	if err = verify(); err != nil {
		return Checkout{}, err
	}
	user, tree, err := r.candidates(ctx, original, next)
	if err != nil {
		return Checkout{}, err
	}
	patch, err := Diff(ctx, r.dir, r.commit, tree)
	if err != nil {
		return Checkout{}, err
	}
	if err = verify(); err != nil {
		return Checkout{}, err
	}
	if len(patch) == 0 {
		if err = r.Clean(ctx, target); err != nil {
			return Checkout{}, err
		}
		return r, nil
	}
	if review == nil {
		return Checkout{}, errors.New("Git changes require review")
	}
	if err = review(ctx, patch); err != nil {
		return Checkout{}, err
	}
	if err = verify(); err != nil {
		return Checkout{}, err
	}
	commit, err := r.commitTree(ctx, tree, message)
	if err != nil {
		return Checkout{}, err
	}
	if err = verify(); err != nil {
		return Checkout{}, err
	}
	if err = ctx.Err(); err != nil {
		return Checkout{}, err
	}
	return r.install(context.WithoutCancel(ctx), current, target, next, user, tree, commit)
}

func validMessage(message string) bool {
	return strings.TrimSpace(message) != "" && utf8.ValidString(message) && !strings.ContainsRune(message, 0)
}

func (r Checkout) commitTree(ctx context.Context, tree, message string) (string, error) {
	oid, err := r.git(ctx, []byte(strings.TrimRight(message, "\n")+"\n"), "commit-tree", tree, "-p", r.commit, "--no-gpg-sign", "-F", "-")
	commit := strings.TrimSpace(string(oid))
	if err != nil || !gitOID.MatchString(commit) {
		return "", errors.New("cannot create the approved commit")
	}
	shape, err := r.text(ctx, "log", "-1", "--format=%T %P", commit)
	if err != nil || shape != tree+" "+r.commit {
		return "", errors.New("unexpected commit tree or parent")
	}
	return commit, nil
}

// Reopen the repository at each authorization boundary. Comparing the handle
// also detects staging and formatting changes that preserve the same Config.
func (r Checkout) verify(ctx context.Context, c instance.Config, next resources.Files) error {
	actual, err := OpenEditable(ctx, r.dir, c)
	if err != nil {
		return err
	}
	if actual != r {
		return errors.New("local Git checkout changed, rerun bootstrap")
	}
	_, err = r.writable(ctx, next)
	return err
}

// Once an approved index update starts, finish and verify it independently
// of cancellation. Never force a checkout or undo a concurrent edit.
func (r Checkout) install(ctx context.Context, current, target instance.Config, next resources.Files, user, tree, commit string) (Checkout, error) {
	original, err := r.text(ctx, "rev-parse", "--verify", r.commit+"^{tree}")
	if err != nil || !gitOID.MatchString(original) {
		return Checkout{}, errors.New("missing initial Git tree")
	}
	if user != original && !r.staged {
		// Synchronize only the index with the approved user files. The
		// working tree already contains these bytes, even after a rename.
		if _, err = r.git(ctx, nil, "read-tree", "-i", "-m", "--no-sparse-checkout", original, user); err != nil {
			return Checkout{}, err
		}
		r.staged = true
		if err = r.verify(ctx, current, next); err != nil {
			return Checkout{}, err
		}
		// An index-only merge has no stat data for the newly staged
		// paths. Verify and refresh it before Git checks for conflicts.
		if _, err = r.git(ctx, nil, "update-index", "--refresh"); err != nil {
			return Checkout{}, err
		}
	}
	if user != tree {
		// A two-tree merge refuses staged conflicts, untracked collisions
		// and edits made after the last inspection.
		if _, err = r.git(ctx, nil, "read-tree", "-u", "-m", "--no-sparse-checkout", user, tree); err != nil {
			return Checkout{}, err
		}
	}
	r.files, r.staged = fingerprint(next), true
	if err = r.verify(ctx, target, next); err != nil {
		return Checkout{}, err
	}
	if _, err = r.git(ctx, nil, "update-ref", "--no-deref", "refs/heads/main", commit, r.commit); err != nil {
		return Checkout{}, err
	}
	installed, err := OpenCheckout(ctx, r.dir, target)
	if err != nil || installed.commit != commit || installed.files != r.files {
		return Checkout{}, errors.New("cannot verify commit, inspect main and local changes before retrying")
	}
	return installed, nil
}

// Build the exact user and proposed trees in a disposable index. Only the
// optional README comes from HEAD. A file already deleted by the operator
// stays deleted even if its location is now occupied by a new directory.
func (r Checkout) candidates(ctx context.Context, original, next resources.Files) (string, string, error) {
	tracked, err := r.tree(ctx, r.commit)
	if err != nil {
		return "", "", err
	}
	meta, err := r.text(ctx, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return "", "", err
	}
	dir, err := os.MkdirTemp(meta, "chomage-review-")
	if err != nil {
		return "", "", err
	}
	defer os.RemoveAll(dir)
	index := filepath.Join(dir, "index")
	expected := map[string]string{}
	if oid := tracked["README.md"]; oid != "" {
		expected["README.md"] = oid
	}
	user, err := r.writeTree(ctx, index, expected, nil, original)
	if err != nil {
		return "", "", err
	}
	if maps.EqualFunc(original, next, bytes.Equal) {
		return user, user, nil
	}
	tree, err := r.writeTree(ctx, index, expected, original, next)
	return user, tree, err
}

// writeTree applies an exact file delta to a private index. The index must
// already contain prior (or be empty on the first workstation pass).
// expected tracks every entry, including the immutable README.
func (r Checkout) writeTree(ctx context.Context, index string, expected map[string]string, prior, files resources.Files) (string, error) {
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

	var updates bytes.Buffer
	add := func(name, oid string) {
		fmt.Fprintf(&updates, "100644 %s\t%s\x00", oid, name)
		expected[name] = oid
	}
	if prior == nil && expected["README.md"] != "" {
		oid := expected["README.md"]
		add("README.md", oid)
	}
	for name := range prior {
		if _, ok := files[name]; !ok {
			fmt.Fprintf(&updates, "0 %s\t%s\x00", strings.Repeat("0", len(r.commit)), name)
			delete(expected, name)
		}
	}
	for _, name := range files.Names() {
		if bytes.Equal(files[name], prior[name]) {
			continue
		}
		oid, err := object(files[name], "hash-object", "-w", "--no-filters", "--stdin")
		if err != nil {
			return "", err
		}
		add(name, oid)
	}
	if updates.Len() != 0 {
		if _, err := r.gitIndex(ctx, index, updates.Bytes(), "update-index", "--add", "-z", "--index-info"); err != nil {
			return "", err
		}
	}
	tree, err := object(nil, "write-tree")
	if err != nil {
		return "", err
	}
	actual, err := r.tree(ctx, tree)
	if err != nil || !maps.Equal(actual, expected) {
		return "", errors.New("the proposed edit would replace or omit a file")
	}
	return tree, nil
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
