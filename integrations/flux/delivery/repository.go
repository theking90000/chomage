// Package delivery establishes the platform binding to the same main commit
// the operator reviewed. Flux alone renders the application tree.
package delivery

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
	"github.com/theking90000/chomage/integrations/gitaccess"
)

type repository struct {
	dir, commit string
}

var gitOID = regexp.MustCompile(`^([a-f0-9]{40}|[a-f0-9]{64})$`)

func (r repository) git(ctx context.Context, in []byte, args ...string) ([]byte, error) {
	if len(args) == 0 {
		return nil, errors.New("missing git operation")
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", "-c", "http.followRedirects=false"}, args...)...)
	cmd.Dir = r.dir
	cmd.Env = gitaccess.Environment(os.Environ())
	cmd.Stdin = bytes.NewReader(in)
	cmd.WaitDelay = time.Second
	b, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s failed, check repository access and branch history", args[0])
	}
	if len(b) > 8<<20 {
		return nil, errors.New("Git response too large")
	}
	return b, nil
}
func (r repository) text(ctx context.Context, args ...string) (string, error) {
	b, err := r.git(ctx, nil, args...)
	return strings.TrimSpace(string(b)), err
}

func openRepository(ctx context.Context, path string, c intent.Config) (repository, error) {
	absolute, err := filepath.Abs(path)
	if err != nil || filepath.Base(absolute) != "chomage.yaml" || c.GitOps == nil {
		return repository{}, errors.New("delivery requires a tracked chomage.yaml at the instance root")
	}
	if !c.GitOps.SingleBranch() {
		return repository{}, errors.New("migrate the GitOps binding to main before proceeding")
	}
	r := repository{dir: filepath.Dir(absolute)}
	root, err := r.text(ctx, "rev-parse", "--show-toplevel")
	if err != nil || root != r.dir {
		return repository{}, errors.New("use the instance repository root")
	}
	for _, args := range [][]string{{"remote", "get-url", "--all", "origin"}, {"remote", "get-url", "--push", "--all", "origin"}} {
		u, err := r.text(ctx, args...)
		if err != nil {
			return repository{}, err
		}
		if normalized, e := intent.SSHRepository(u); e != nil || normalized != c.GitOps.Repository {
			return repository{}, errors.New("origin must match the configured GitOps repository for both fetch and push")
		}
	}
	r.commit, err = r.text(ctx, "rev-parse", "--verify", "HEAD")
	if err != nil || !gitOID.MatchString(r.commit) {
		return repository{}, errors.New("commit the instance before reconciliation")
	}
	if err := r.clean(ctx, c); err != nil {
		return repository{}, err
	}
	return r, nil
}
func (r repository) clean(ctx context.Context, c intent.Config) error {
	branch, err := r.text(ctx, "symbolic-ref", "HEAD")
	if err != nil || branch != "refs/heads/main" {
		return errors.New("check out main before reconciliation")
	}
	head, err := r.text(ctx, "rev-parse", "--verify", "HEAD")
	if err != nil || head != r.commit {
		return errors.New("local Git revision changed, rerun bootstrap")
	}
	files, err := intent.ReadFiles(filepath.Join(r.dir, intent.RootFile))
	if err != nil {
		return err
	}
	source, err := files.Compile()
	if err != nil || !reflect.DeepEqual(source, c) {
		return errors.New("configuration changed during observation, rerun bootstrap")
	}
	tree, err := r.git(ctx, nil, "ls-tree", "-r", "-z", r.commit, "--", intent.RootFile, "resources", "deploy")
	if err != nil {
		return errors.New("cannot inspect the committed instance")
	}
	tracked := map[string]bool{}
	for _, entry := range strings.Split(string(tree), "\x00") {
		if entry == "" {
			continue
		}
		info, name, ok := strings.Cut(entry, "\t")
		if !ok || !strings.HasPrefix(info, "100644 blob ") {
			return errors.New("unsafe executable, link or submodule in the instance tree")
		}
		tracked[name] = true
	}
	if !tracked["deploy/kustomization.yaml"] {
		return errors.New("commit the native deploy/kustomization.yaml before connecting Flux")
	}
	for name, source := range files {
		data, e := r.git(ctx, nil, "cat-file", "blob", r.commit+":"+name)
		if !tracked[name] || e != nil || !bytes.Equal(source, data) {
			return errors.New("configuration differs from the committed Git object")
		}
	}
	for name := range tracked {
		if intent.ResourcePath(name) && files[name] == nil {
			return errors.New("the local resource inventory is incomplete")
		}
	}
	status, err := r.git(ctx, nil, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignored=matching", "--", intent.RootFile, "resources", "deploy", ".sops.yaml", "recovery")
	if err != nil || len(status) != 0 {
		return errors.New("commit all configuration, deployment and recovery edits before reconciliation")
	}
	return nil
}

// An existing remote revision must be an ancestor of the local one.
// Never pull, merge, rewrite history or publish a detached working tree.
func (r repository) ahead(ctx context.Context, remote string) (bool, error) {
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
