package gitaccess

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
)

type Checkout struct {
	dir, commit string
	files       [32]byte
	staged      bool
	bare        bool
}

var gitOID = regexp.MustCompile(`^([a-f0-9]{40}|[a-f0-9]{64})$`)

// Bound the response while reading, before a remote tree or blob could
// exhaust memory. Returning a short write makes os/exec close the pipe.
type limitedOutput struct {
	buf   bytes.Buffer
	limit int
}

func (w *limitedOutput) Write(p []byte) (int, error) {
	if len(p) > w.limit-w.buf.Len() {
		return 0, errors.New("Git response too large")
	}
	return w.buf.Write(p)
}

func output(cmd *exec.Cmd, limit int) ([]byte, error) {
	out := limitedOutput{limit: limit}
	cmd.Stdout = &out
	err := cmd.Run()
	return out.buf.Bytes(), err
}

func (r Checkout) git(ctx context.Context, in []byte, args ...string) ([]byte, error) {
	return r.gitIndex(ctx, "", in, args...)
}

func (r Checkout) gitIndex(ctx context.Context, index string, in []byte, args ...string) ([]byte, error) {
	if len(args) == 0 {
		return nil, errors.New("missing git operation")
	}
	if args[0] != "read-tree" || len(args) < 2 || args[1] != "-u" { // Never kill an in-progress worktree update.
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
	}
	options := []string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null",
		"-c", "core.autocrlf=false", "-c", "core.attributesFile=/dev/null", "-c", "gc.auto=0", "-c", "submodule.recurse=false"}
	env := Environment(os.Environ())
	if r.bare {
		env = []string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1"}
		options = append(options, "-c", "user.name=Chomage editor", "-c", "user.email=editor@chomage.invalid")
	} else if args[0] == "commit-tree" || args[0] == "update-ref" {
		for key, fallback := range map[string]string{"user.name": "Chomage bootstrap", "user.email": "bootstrap@chomage.invalid"} {
			if value, _ := r.text(ctx, "config", "--get", key); value == "" {
				options = append(options, "-c", key+"="+fallback)
			}
		}
	}
	cmd := exec.CommandContext(ctx, "git", append(options, args...)...)
	cmd.Dir = r.dir
	cmd.Env = append(env, "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=", "GIT_ATTR_NOSYSTEM=1")
	if index != "" {
		cmd.Env = append(cmd.Env, "GIT_INDEX_FILE="+index)
	}
	cmd.Stdin = bytes.NewReader(in)
	cmd.WaitDelay = time.Second
	limit := 8 << 20
	if args[0] == "cat-file" && len(args) > 1 && args[1] == "--batch" {
		limit = resources.MaxBundle + 128*resources.MaxFiles
	}
	b, err := output(cmd, limit)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("git %s failed, check repository access and branch history", args[0])
	}
	return b, nil
}
func (r Checkout) text(ctx context.Context, args ...string) (string, error) {
	b, err := r.git(ctx, nil, args...)
	return strings.TrimSpace(string(b)), err
}

// OpenCheckout requires an exact clean main checkout.
func OpenCheckout(ctx context.Context, path string, c instance.Config) (Checkout, error) {
	return open(ctx, path, c, false)
}

// OpenEditable additionally permits a complete set of manual YAML edits.
// Either all edits must be staged exactly as written, or none may be staged.
func OpenEditable(ctx context.Context, path string, desired instance.Config) (Checkout, error) {
	return open(ctx, path, desired, true)
}

func open(ctx context.Context, path string, c instance.Config, editable bool) (Checkout, error) {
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
		if normalized, e := coreapi.SSHRepository(u); e != nil || normalized != c.GitOps.Repository {
			return Checkout{}, errors.New("origin must match the configured GitOps repository for both fetch and push")
		}
	}
	branch, err := r.text(ctx, "symbolic-ref", "HEAD")
	if err != nil || branch != "refs/heads/main" {
		return Checkout{}, errors.New("check out main before reconciliation")
	}
	r.commit, err = r.text(ctx, "rev-parse", "--verify", "HEAD")
	if err != nil || !gitOID.MatchString(r.commit) {
		return Checkout{}, errors.New("commit the instance before reconciliation")
	}
	if err = r.inspect(ctx, c, editable); err != nil {
		return Checkout{}, err
	}
	return r, nil
}

func (r Checkout) Clean(ctx context.Context, c instance.Config) error {
	actual, err := OpenCheckout(ctx, r.dir, c)
	if err != nil {
		return err
	}
	if actual != r {
		return errors.New("local Git checkout changed, rerun bootstrap")
	}
	return nil
}

// tree returns the exact object IDs for all permitted instance files.
func (r Checkout) tree(ctx context.Context, revision string) (map[string]string, error) {
	tree, err := r.git(ctx, nil, "ls-tree", "-r", "-z", revision)
	if err != nil {
		return nil, errors.New("cannot inspect the committed instance")
	}
	return entries(tree, "100644 blob ", "")
}

// Both the index and committed tree must contain ordinary stage-zero files.
// A lower-case or non-H index status can hide edits from Git.
func (r Checkout) index(ctx context.Context) (map[string]string, error) {
	raw, err := r.git(ctx, nil, "ls-files", "-v", "--stage", "-z")
	if err != nil {
		return nil, err
	}
	return entries(raw, "H 100644 ", " 0")
}

func entries(raw []byte, prefix, suffix string) (map[string]string, error) {
	tracked := map[string]string{}
	for entry := range strings.SplitSeq(string(raw), "\x00") {
		if entry == "" {
			continue
		}
		info, name, ok := strings.Cut(entry, "\t")
		oid, regular := strings.CutPrefix(info, prefix)
		oid, stage := strings.CutSuffix(oid, suffix)
		if !ok || !regular || !stage || !gitOID.MatchString(oid) || tracked[name] != "" {
			return nil, errors.New("unsupported Git entry, conflict or hidden index flag")
		}
		if !resources.ResourcePath(name) && name != "README.md" {
			return nil, errors.New("instance Git must contain only YAML resources and an optional README.md")
		}
		tracked[name] = oid
	}
	return tracked, nil
}

func (r Checkout) Revision() string  { return r.commit }
func (r Checkout) Directory() string { return r.dir }
