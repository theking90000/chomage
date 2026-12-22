package gitaccess

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/theking90000/chomage/applications/core/api"
)

// Profile keeps the CLI's role-specific signers separate from the public
// OpenSSH directory. The in-cluster editor uses mounted keys instead.
type Profile struct {
	Dir               string
	Reader, Bootstrap []byte
}

// Remote connects a local repository to one exact pinned SSH origin. It has
// no provider credentials and cannot register a key or change a Git setting.
type Remote struct {
	Directory, URL string
	Profile        Profile
	mounted        bool
	reuseReader    bool
}

func (r Remote) command(ctx context.Context, role string, args ...string) ([]byte, error) {
	if canonical, e := coreapi.SSHRepository(r.URL); !filepath.IsAbs(r.Directory) || e != nil || canonical != r.URL {
		return nil, errors.New("expected a dedicated repository directory and SSH URL")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	env, err := pinned(r.Profile.Dir, role, r.reuseReader, !r.mounted)
	if err != nil {
		return nil, err
	}
	if !r.mounted {
		var key []byte
		switch role {
		case "git-reader":
			key = r.Profile.Reader
		case "git-bootstrap":
			key = r.Profile.Bootstrap
		default:
			return nil, errors.New("invalid workstation Git role")
		}
		_, stop, err := serveKey(ctx, r.Profile.Dir, key)
		if err != nil {
			return nil, err
		}
		defer stop()
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	options := []string{"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "protocol.version=2", "-c", "push.followTags=false"}
	run := func(argv ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "git", append(options, argv...)...)
		cmd.Env = env
		cmd.Dir = r.Directory
		cmd.WaitDelay = time.Second
		out, e := output(cmd, 1<<20)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if e != nil {
			return out, errors.New("pinned Git request failed, check SSH host identity, key access and branch protection")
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

// ReaderSession is for a single reconciliation with its own private, temporary
// profile. Share only the SSH transport. Each verification still runs ls-remote.
func (r Remote) ReaderSession() (head func(context.Context) (string, error), closeReader func()) {
	r.reuseReader = true
	return r.Head, func() {
		env, err := pinned(r.Profile.Dir, "git-reader", true, false)
		if err != nil {
			return
		}
		// Best effort on interruption. ControlPersist also bounds idle lifetime.
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		host, _, _ := strings.Cut(strings.TrimPrefix(r.URL, "ssh://"), "/")
		cmd := exec.CommandContext(ctx, "ssh", "-F", "/dev/null", "-S", readerSocket(r.Profile.Dir), "-O", "exit", "ssh://"+host)
		cmd.Env = env
		_ = cmd.Run()
	}
}

// Head uses the same read-only identity that will run in Flux.
func (r Remote) Head(ctx context.Context) (string, error) {
	out, err := r.command(ctx, "git-reader", "ls-remote", "--refs", r.URL, "refs/heads/main")
	if err != nil {
		return "", err
	}
	if len(out) == 0 {
		return "", nil
	}
	oid, tail, ok := strings.Cut(string(out), "\t")
	if !ok || !gitOID.MatchString(oid) || tail != "refs/heads/main\n" {
		return "", errors.New("unexpected main branch response")
	}
	return oid, nil
}

func (r Remote) empty(ctx context.Context) error {
	out, err := r.command(ctx, "git-reader", "ls-remote", r.URL)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(out)) != 0 {
		return errors.New("remote contains references, preserve the existing history")
	}
	return nil
}

// Publish uses the workstation credential. In-cluster callers can only
// publish a tree prepared by Bare, using the separate writer identity.
func (r Remote) Publish(ctx context.Context, previous, oid string) error {
	return r.publish(ctx, "git-bootstrap", previous, oid)
}

func (r Remote) publish(ctx context.Context, role, previous, oid string) error {
	if !gitOID.MatchString(oid) || previous != "" && !gitOID.MatchString(previous) {
		return errors.New("invalid publication revision")
	}
	if previous == "" {
		if err := r.empty(ctx); err != nil {
			return err
		}
	} else {
		actual, err := r.Head(ctx)
		if err != nil {
			return err
		}
		if actual != previous {
			return ErrRevision
		}
		if _, err = r.command(ctx, role, "merge-base", "--is-ancestor", previous, oid); err != nil {
			return errors.New("only a fast-forward main update is supported")
		}
	}
	// The ancestry check forbids rewriting history. The explicit lease also
	// protects against main being deleted or rewound after that check.
	result, pushErr := r.command(ctx, role, "push", "--porcelain", "--no-follow-tags", "--recurse-submodules=no",
		"--force-with-lease=refs/heads/main:"+previous, r.URL, oid+":refs/heads/main")

	// Even a failed or interrupted push may have landed. Never retry a write
	// before checking with the independent reader.
	verify, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	head, err := r.Head(verify)
	if err == nil && head == oid {
		return nil
	}
	if err == nil && pushErr != nil && head != previous && bytes.Contains(result, []byte("[rejected]")) {
		return ErrRevision
	}
	return errors.New("remote commit unconfirmed with the Flux reader, verify main before retrying")
}
