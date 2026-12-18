package gitaccess

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
)

type Checkout struct {
	dir, commit string
}

var gitOID = regexp.MustCompile(`^([a-f0-9]{40}|[a-f0-9]{64})$`)

func (r Checkout) git(ctx context.Context, in []byte, args ...string) ([]byte, error) {
	return r.gitIndex(ctx, "", in, args...)
}

func (r Checkout) gitIndex(ctx context.Context, index string, in []byte, args ...string) ([]byte, error) {
	if len(args) == 0 {
		return nil, errors.New("missing git operation")
	}
	if args[0] != "merge" { // Do not kill an in-progress worktree update.
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
	}
	options := []string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null",
		"-c", "core.autocrlf=false", "-c", "core.attributesFile=/dev/null", "-c", "gc.auto=0", "-c", "submodule.recurse=false"}
	switch args[0] {
	case "merge":
		options = append(options, "-c", "merge.autoStash=false", "-c", "branch.main.mergeOptions=")
		fallthrough
	case "commit-tree", "update-ref":
		for key, fallback := range map[string]string{"user.name": "Chomage bootstrap", "user.email": "bootstrap@chomage.invalid"} {
			if value, _ := r.text(ctx, "config", "--get", key); value == "" {
				options = append(options, "-c", key+"="+fallback)
			}
		}
	}
	cmd := exec.CommandContext(ctx, "git", append(options, args...)...)
	cmd.Dir = r.dir
	cmd.Env = append(Environment(os.Environ()), "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=", "GIT_ATTR_NOSYSTEM=1")
	if index != "" {
		cmd.Env = append(cmd.Env, "GIT_INDEX_FILE="+index)
	}
	cmd.Stdin = bytes.NewReader(in)
	cmd.WaitDelay = time.Second
	b, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("git %s failed, check repository access and branch history", args[0])
	}
	if len(b) > 8<<20 {
		return nil, errors.New("Git response too large")
	}
	return b, nil
}
func (r Checkout) text(ctx context.Context, args ...string) (string, error) {
	b, err := r.git(ctx, nil, args...)
	return strings.TrimSpace(string(b)), err
}

func OpenCheckout(ctx context.Context, path string, c intent.Config) (Checkout, error) {
	absolute, err := filepath.Abs(path)
	if err != nil || c.GitOps == nil || !c.GitOps.SingleBranch() {
		return Checkout{}, errors.New("use the instance root with a single main branch")
	}
	r := Checkout{dir: absolute}
	root, err := r.text(ctx, "rev-parse", "--show-toplevel")
	if err != nil || root != r.dir {
		return Checkout{}, errors.New("use the instance repository root")
	}
	for _, args := range [][]string{{"remote", "get-url", "--all", "origin"}, {"remote", "get-url", "--push", "--all", "origin"}} {
		u, err := r.text(ctx, args...)
		if err != nil {
			return Checkout{}, err
		}
		if normalized, e := intent.SSHRepository(u); e != nil || normalized != c.GitOps.Repository {
			return Checkout{}, errors.New("origin must match the configured GitOps repository for both fetch and push")
		}
	}
	r.commit, err = r.text(ctx, "rev-parse", "--verify", "HEAD")
	if err != nil || !gitOID.MatchString(r.commit) {
		return Checkout{}, errors.New("commit the instance before reconciliation")
	}
	if err := r.Clean(ctx, c); err != nil {
		return Checkout{}, err
	}
	return r, nil
}
func (r Checkout) Clean(ctx context.Context, c intent.Config) error {
	branch, err := r.text(ctx, "symbolic-ref", "HEAD")
	if err != nil || branch != "refs/heads/main" {
		return errors.New("check out main before reconciliation")
	}
	head, err := r.text(ctx, "rev-parse", "--verify", "HEAD")
	if err != nil || head != r.commit {
		return errors.New("local Git revision changed, rerun bootstrap")
	}
	files, err := intent.ReadFiles(r.dir)
	if err != nil {
		return err
	}
	source, err := files.Draft()
	if err != nil || !reflect.DeepEqual(source, c) {
		return errors.New("configuration changed during observation, rerun bootstrap")
	}
	tracked, err := r.tree(ctx, r.commit)
	if err != nil {
		return err
	}
	for name, source := range files {
		data, e := r.git(ctx, nil, "cat-file", "blob", tracked[name])
		if e != nil || !bytes.Equal(source, data) {
			return errors.New("configuration differs from the committed Git object")
		}
	}
	for name := range tracked {
		if intent.ResourcePath(name) && files[name] == nil {
			return errors.New("the local resource inventory is incomplete")
		}
	}
	status, err := r.git(ctx, nil, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignored=matching")
	if err != nil || len(status) != 0 {
		return errors.New("commit all resource edits before reconciliation")
	}
	return nil
}

// tree returns the exact object IDs for all permitted instance files.
func (r Checkout) tree(ctx context.Context, revision string) (map[string]string, error) {
	tree, err := r.git(ctx, nil, "ls-tree", "-r", "-z", revision)
	if err != nil {
		return nil, errors.New("cannot inspect the committed instance")
	}
	tracked := map[string]string{}
	for entry := range strings.SplitSeq(string(tree), "\x00") {
		if entry == "" {
			continue
		}
		info, name, ok := strings.Cut(entry, "\t")
		oid, regular := strings.CutPrefix(info, "100644 blob ")
		if !ok || !regular || !gitOID.MatchString(oid) {
			return nil, errors.New("unsafe executable, link or submodule in the instance tree")
		}
		if !intent.ResourcePath(name) && name != "README.md" {
			return nil, errors.New("instance Git must contain only YAML resources and an optional README.md")
		}
		tracked[name] = oid
	}
	return tracked, nil
}

// Ahead accepts only a remote revision that is an ancestor of local main.
func (r Checkout) Ahead(ctx context.Context, remote string) (bool, error) {
	if !gitOID.MatchString(remote) {
		return false, errors.New("remote main unavailable, finish initialization first")
	}
	if remote == r.commit {
		return false, nil
	}
	if _, err := r.text(ctx, "merge-base", "--is-ancestor", remote, r.commit); err != nil {
		return false, errors.New("main has changed on the remote, synchronize the checkout before continuing")
	}
	return true, nil
}

func (r Checkout) Revision() string  { return r.commit }
func (r Checkout) Directory() string { return r.dir }
