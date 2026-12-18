package gitaccess

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
)

// Remote connects a local repository to one exact pinned SSH origin. It has
// no provider credentials and cannot register a key or change a Git setting.
type Remote struct {
	Directory, Profile, URL string
}

var object = regexp.MustCompile(`^(?:[a-f0-9]{40}|[a-f0-9]{64})$`)

func (r Remote) command(ctx context.Context, role string, args ...string) ([]byte, error) {
	if canonical, e := intent.SSHRepository(r.URL); !filepath.IsAbs(r.Directory) || e != nil || canonical != r.URL {
		return nil, errors.New("expected a dedicated repository directory and SSH URL")
	}
	env, err := Pinned(r.Profile, role)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	options := []string{"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "protocol.version=2", "-c", "push.followTags=false"}
	run := func(argv ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "git", append(options, argv...)...)
		cmd.Env = env
		cmd.Dir = r.Directory
		cmd.WaitDelay = time.Second
		out, e := cmd.Output()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if e != nil || len(out) > 1<<20 {
			return nil, errors.New("pinned Git request failed, check SSH host identity, key access and branch protection")
		}
		return out, nil
	}
	url, e := run("ls-remote", "--get-url", r.URL)
	if e != nil {
		return nil, e
	}
	if string(url) != r.URL+"\n" {
		return nil, errors.New("unexpected Git URL rewrite")
	}
	return run(args...)
}

// Head uses the same read-only identity that will run in Flux.
func (r Remote) Head(ctx context.Context) (string, error) {
	out, err := r.command(ctx, "flux", "ls-remote", "--refs", r.URL, "refs/heads/main")
	if err != nil {
		return "", err
	}
	if len(out) == 0 {
		return "", nil
	}
	oid, tail, ok := strings.Cut(string(out), "\t")
	if !ok || !object.MatchString(oid) || tail != "refs/heads/main\n" {
		return "", errors.New("unexpected main branch response")
	}
	return oid, nil
}

func (r Remote) empty(ctx context.Context) error {
	out, err := r.command(ctx, "flux", "ls-remote", r.URL)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(out)) != 0 {
		return errors.New("remote contains references, preserve the existing history")
	}
	return nil
}

// Publish sends only one exact commit and one branch. No force or implicit
// tags. The write and its independent verification use different identities.
func (r Remote) Publish(ctx context.Context, previous, oid string, checkDashboard bool) error {
	if !object.MatchString(oid) || previous != "" && !object.MatchString(previous) {
		return errors.New("invalid publication revision")
	}
	if previous == "" {
		if err := r.empty(ctx); err != nil {
			return err
		}
	} else {
		actual, err := r.Head(ctx)
		if err != nil || actual != previous {
			return errors.New("remote main changed before publication")
		}
		if _, err = r.command(ctx, "git-writer", "merge-base", "--is-ancestor", previous, oid); err != nil {
			return errors.New("only a fast-forward main update is supported")
		}
	}
	args := []string{"push", "--porcelain", "--no-follow-tags", "--recurse-submodules=no", r.URL, oid + ":refs/heads/main"}
	if checkDashboard {
		// This verifies the receive-pack handshake. Remote branch rules may
		// still refuse an actual update by the dashboard later.
		probe := append([]string{"push", "--dry-run"}, args[1:]...)
		if _, err := r.command(ctx, "dashboard-writer", probe...); err != nil {
			return errors.New("dashboard key could not open the repository for writing")
		}
	}
	if _, err := r.command(ctx, "git-writer", args...); err != nil {
		return errors.New("Git publisher push unconfirmed, check write access and inspect main before retrying")
	}
	remote, err := r.Head(ctx)
	if err != nil || remote != oid {
		return errors.New("remote commit unconfirmed with the Flux reader, verify main before retrying")
	}
	return nil
}
