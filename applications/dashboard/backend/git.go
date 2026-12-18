package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/gitaccess"
	"golang.org/x/crypto/ssh"
)

const (
	mainRef      = "refs/heads/main"
	maxRepoBytes = 32 << 20
	maxEntries   = 4096
)

var (
	errGit      = errors.New("Git operation failed. Verify the repository, branch and deploy key.")
	errConflict = errors.New("Git revision changed. Refresh before editing.")
	errPush     = errors.New("Push unconfirmed. Verify the latest revision and write access before retrying.")
	errSize     = errors.New("Repository exceeds dashboard limits.")
	oidPattern  = regexp.MustCompile("^[0-9a-f]{40}$")
)

type repository struct {
	url, local string
	reader     credential
}
type gitSession struct {
	dir, remote, head string
	env, baseEnv      []string
	writer            credential
	recheck           func(context.Context) error
}

func validRemote(url string) bool {
	canonical, err := intent.SSHRepository(url)
	return err == nil && canonical == url
}

// Test-only file transport. A local Git server can otherwise run hooks or
// consult configuration from the remote filesystem. Accept a plain temporary
// git init --bare repository, never a working tree or a configured remote.
var localPath = regexp.MustCompile("^/tmp/[A-Za-z0-9._/-]+$")
var bareConfig = regexp.MustCompile("(?i)^(repositoryformatversion = 0|filemode = (true|false)|bare = true|logallrefupdates = (true|false))$")

func fixture(dir string) bool {
	if !localPath.MatchString(dir) || filepath.Clean(dir) != dir {
		return false
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil || resolved != dir {
		return false
	}
	var files int
	var size int64
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return errSetup
		}
		files++
		key := strings.TrimPrefix(path, dir+"/")
		if files > maxEntries*4 || key == "objects/info/alternates" || key == "objects/info/http-alternates" ||
			key == "config.worktree" || strings.HasPrefix(key, "hooks/") && !strings.HasSuffix(key, ".sample") {
			return errSetup
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() {
			return errSetup
		}
		size += info.Size()
		if size > maxRepoBytes*2 {
			return errSize
		}
		return nil
	})
	if err != nil {
		return false
	}
	config, err := smallFile(dir, "config", 8192, false)
	if err != nil {
		return false
	}
	lines := strings.Split(strings.TrimSpace(string(config)), "\n")
	if lines[0] != "[core]" {
		return false
	}
	bare := false
	for _, s := range lines[1:] {
		line := strings.TrimSpace(s)
		if !bareConfig.MatchString(line) {
			return false
		}
		bare = bare || strings.EqualFold(line, "bare = true")
	}
	return bare
}

// Kubernetes projected volumes use relative links. Resolve them only inside
// the mounted directory and never follow a link out to another credential.
func smallFile(dir, name string, limit int64, private bool) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, errSetup
	}
	defer root.Close()
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errSetup
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit || private && info.Mode().Perm()&0037 != 0 {
		return nil, errSetup
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, errSetup
	}
	return data, nil
}

type credential struct {
	url, public string
	key, hosts  []byte
}

// Treat each projection as a unit. Reading through one timestamped directory
// avoids combining a new repository pin with a previous key during rotation.
func projected(dir, url string) (credential, error) {
	version, err := os.Readlink(filepath.Join(dir, "..data"))
	if err != nil || !filepath.IsLocal(version) || filepath.Base(version) != version || !strings.HasPrefix(version, "..") || !validRemote(url) {
		return credential{}, errSetup
	}
	pin, err := smallFile(dir, filepath.Join(version, "repository"), 2048, false)
	if err != nil || strings.TrimSuffix(string(pin), "\n") != url {
		return credential{}, errSetup
	}
	hosts, err := smallFile(dir, filepath.Join(version, "known_hosts"), 32<<10, false)
	if err != nil || len(bytes.TrimSpace(hosts)) == 0 {
		return credential{}, errSetup
	}
	host := (intent.GitOps{Repository: url}).Host()
	var trusted []byte
	for remaining := bytes.TrimSpace(hosts); len(remaining) > 0; {
		marker, names, pub, _, rest, e := ssh.ParseKnownHosts(remaining)
		if e != nil || marker != "" || len(names) != 1 || names[0] != host || pub.Type() != ssh.KeyAlgoED25519 {
			return credential{}, errSetup
		}
		trusted = append(trusted, host+" "...)
		trusted = append(trusted, ssh.MarshalAuthorizedKey(pub)...)
		remaining = bytes.TrimSpace(rest)
	}
	key, err := smallFile(dir, filepath.Join(version, "identity"), 16<<10, true)
	if err != nil {
		return credential{}, errSetup
	}
	signer, err := ssh.ParsePrivateKey(key)
	if err != nil || signer.PublicKey().Type() != ssh.KeyAlgoED25519 {
		clear(key)
		return credential{}, errSetup
	}
	return credential{url, ssh.FingerprintSHA256(signer.PublicKey()), key, trusted}, nil
}

// OpenSSH requires owner-only private keys. The reader and writer use
// different private directories and each Git command selects just one.
func (c credential) install(dir, role string) ([]string, error) {
	if len(c.key) == 0 || len(c.hosts) == 0 || (role != "flux" && role != "dashboard-writer") {
		return nil, errSetup
	}
	if os.WriteFile(filepath.Join(dir, role), c.key, 0600) != nil || os.WriteFile(filepath.Join(dir, "known_hosts"), c.hosts, 0600) != nil {
		return nil, errSetup
	}
	env, err := gitaccess.Pinned(dir, role)
	if err != nil {
		return nil, errSetup
	}
	var pinned []string
	for _, v := range env {
		if strings.HasPrefix(v, "GIT_SSH_") || strings.HasPrefix(v, "GIT_ALLOW_PROTOCOL=") {
			pinned = append(pinned, v)
		}
	}
	return pinned, nil
}

type limitedOutput struct {
	buf       bytes.Buffer
	remaining int
}

func (w *limitedOutput) Write(p []byte) (int, error) {
	if len(p) > w.remaining {
		return 0, errSize
	}
	w.remaining -= len(p)
	return w.buf.Write(p)
}

func (s *gitSession) command(ctx context.Context, maxBytes int, input []byte, args ...string) ([]byte, error) {
	fixed := []string{"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "credential.helper=",
		"-c", "http.followRedirects=false", "-c", "submodule.recurse=false", "-c", "transfer.fsckObjects=true",
		"-c", "fetch.unpackLimit=1", "-c", "pack.threads=1", "-c", "gc.auto=0"}
	cmd := exec.CommandContext(ctx, "/usr/bin/git", append(fixed, args...)...)
	cmd.Env = s.env
	cmd.Dir = s.dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	output := &limitedOutput{remaining: maxBytes}
	cmd.Stdin = bytes.NewReader(input)
	cmd.Stdout = output
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		return nil, errGit
	}
	return output.buf.Bytes(), nil
}

func (s *gitSession) oid(ctx context.Context, input []byte, args ...string) (string, error) {
	data, err := s.command(ctx, 128, input, args...)
	id := strings.TrimSpace(string(data))
	if err != nil || !oidPattern.MatchString(id) {
		return "", errGit
	}
	return id, nil
}

func (r repository) withSession(ctx context.Context, fn func(*gitSession) error) error {
	dir, err := os.MkdirTemp("/tmp", "chomage-dashboard-")
	if err != nil {
		return errGit
	}
	defer os.RemoveAll(dir)
	env := []string{"HOME=" + dir, "PATH=/usr/bin:/bin", "LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_ATTR_NOSYSTEM=1", "GIT_NO_REPLACE_OBJECTS=1", "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=Chomage dashboard", "GIT_COMMITTER_NAME=Chomage dashboard",
		"GIT_AUTHOR_EMAIL=dashboard@chomage.invalid", "GIT_COMMITTER_EMAIL=dashboard@chomage.invalid"}
	s := &gitSession{dir: dir, remote: r.url, env: env, baseEnv: env[:len(env):len(env)]}
	if r.local != "" {
		if r.url != "" || !fixture(r.local) {
			return errSetup
		}
		s.remote = "file://" + r.local
		s.env = append(env, "GIT_ALLOW_PROTOCOL=file")
	} else {
		if !validRemote(r.url) || r.reader.url != r.url {
			return errSetup
		}
		pinned, err := r.reader.install(dir, "flux")
		if err != nil {
			return errSetup
		}
		s.env = append(env, pinned...)
	}
	if _, err = s.command(ctx, 4096, nil, "init", "--quiet", "--bare", "--template=", "--initial-branch=main"); err != nil {
		return err
	}
	if _, err = s.command(ctx, 4096, nil, "fetch", "--quiet", "--depth=1", "--no-tags", "--no-recurse-submodules", "--no-auto-maintenance", "--no-write-fetch-head", s.remote, mainRef+":refs/dashboard/base"); err != nil {
		return err
	}
	s.head, err = s.oid(ctx, nil, "rev-parse", "--verify", "refs/dashboard/base^{commit}")
	if err != nil {
		return err
	}
	return fn(s)
}

func (s gitSession) push(ctx context.Context, id string) error {
	if !strings.HasPrefix(s.remote, "file://") {
		if s.recheck == nil || s.writer.url != s.remote || s.recheck(ctx) != nil {
			return errBinding
		}
		dir, err := os.MkdirTemp(s.dir, "writer-")
		if err != nil {
			return errSetup
		}
		defer os.RemoveAll(dir)
		pinned, err := s.writer.install(dir, "dashboard-writer")
		if err != nil {
			return errSetup
		}
		s.env = append(s.baseEnv, pinned...)
	}
	_, err := s.command(ctx, 4096, nil, "push", "--porcelain", "--no-verify", "--no-follow-tags", "--recurse-submodules=no", s.remote, id+":"+mainRef)
	return err
}

func (s *gitSession) remoteHead(ctx context.Context) (string, error) {
	if s.recheck != nil && s.recheck(ctx) != nil {
		return "", errBinding
	}
	b, err := s.command(ctx, 256, nil, "ls-remote", "--refs", s.remote, mainRef)
	id, ref, ok := strings.Cut(strings.TrimSpace(string(b)), "\t")
	if err != nil || !ok || ref != mainRef || !oidPattern.MatchString(id) {
		return "", errGit
	}
	return id, nil
}

func (s *gitSession) publish(ctx context.Context, edit editRequest) (string, error) {
	if !edit.valid(true) {
		return "", errDocument
	}
	if edit.Revision != s.head {
		return "", errConflict
	}
	blob, err := s.oid(ctx, []byte(edit.Content), "hash-object", "--no-filters", "-w", "--stdin")
	if err != nil {
		return "", err
	}
	if _, err = s.command(ctx, 4096, nil, "read-tree", s.head); err != nil {
		return "", err
	}
	// NUL-delimited index records preserve arbitrary approved UTF-8 paths, even
	// when they contain spaces, commas or other command-line punctuation.
	record := []byte("100644 " + blob + "\t" + edit.Path + "\x00")
	if _, err = s.command(ctx, 4096, record, "update-index", "-z", "--index-info"); err != nil {
		return "", err
	}
	tree, err := s.oid(ctx, nil, "write-tree")
	if err != nil {
		return "", err
	}
	// Recheck the entire candidate tree, including files hidden from the UI.
	// A new document must not push the next dashboard read over its limits.
	if _, err := s.entries(ctx, tree); err != nil {
		return "", err
	}
	names, err := s.command(ctx, 4096, nil, "diff-tree", "--no-commit-id", "--no-ext-diff", "--no-textconv", "--no-renames", "--name-only", "-r", "-z", s.head, tree)
	if err != nil || string(names) != edit.Path+"\x00" {
		return "", errGit
	}
	id, err := s.oid(ctx, []byte(edit.Message+"\n"), "commit-tree", tree, "-p", s.head, "-F", "-")
	if err != nil {
		return "", err
	}
	current, err := s.remoteHead(ctx)
	if err != nil {
		return "", err
	}
	if current != s.head {
		return "", errConflict
	}
	pushErr := s.push(ctx, id)
	if errors.Is(pushErr, errBinding) || errors.Is(pushErr, errSetup) {
		return "", pushErr
	}
	current, err = s.remoteHead(ctx)
	if err != nil {
		return "", errPush
	}
	if current == id {
		return id, nil
	}
	if pushErr != nil && current != s.head {
		return "", errConflict
	}
	return "", errPush
}
