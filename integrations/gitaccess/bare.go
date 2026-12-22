package gitaccess

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"os"
	"strconv"
	"strings"

	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
)

// Bare owns one private snapshot of main and a disposable Git index. A
// prepared tree stays immutable, even if a caller edits its proposal later.
type Bare struct {
	repo    Checkout
	remote  Remote
	files   resources.Files
	tracked map[string]string
	cluster string
	tree    string
}

// Fetch reads the instance with the reader only. The profile must contain
// known_hosts and git-reader. Only Publish uses git-writer.
func Fetch(ctx context.Context, profile, url string) (*Bare, error) {
	dir, err := os.MkdirTemp("", "chomage-editor-")
	if err != nil {
		return nil, err
	}
	b := &Bare{repo: Checkout{dir: dir, bare: true}, remote: Remote{Directory: dir, Profile: Profile{Dir: profile}, mounted: true, URL: url}}
	if err = b.fetch(ctx); err != nil {
		b.Close()
		return nil, err
	}
	return b, nil
}

func (b *Bare) Close() error {
	dir := b.repo.dir
	*b = Bare{}
	return os.RemoveAll(dir)
}

func (b *Bare) Revision() string    { return b.repo.commit }
func (b *Bare) ClusterName() string { return b.cluster }

func (b *Bare) Files() resources.Files {
	result := resources.Files{}
	for name, data := range b.files {
		result[name] = bytes.Clone(data)
	}
	return result
}

func (b *Bare) fetch(ctx context.Context) error {
	r := &b.repo
	if _, err := r.git(ctx, nil, "init", "--bare", "--template=", "--initial-branch=main"); err != nil {
		return err
	}
	if _, err := b.remote.command(ctx, "git-reader", "fetch", "--depth=1", "--no-tags", "--no-recurse-submodules", "--no-write-fetch-head", b.remote.URL, "refs/heads/main:refs/editor/base"); err != nil {
		return err
	}
	var err error
	r.commit, err = r.text(ctx, "rev-parse", "--verify", "refs/editor/base^{commit}")
	if err != nil || !gitOID.MatchString(r.commit) {
		return errors.New("cannot establish main revision")
	}
	b.tracked, err = r.tree(ctx, r.commit)
	if err != nil {
		return err
	}
	b.files, err = r.readBlobs(ctx, b.tracked)
	if err != nil {
		return err
	}
	current, err := instance.Draft(b.files)
	if err != nil || current.GitOps == nil || current.GitOps.Repository != b.remote.URL || !current.GitOps.SingleBranch() {
		return errors.New("main must contain a valid instance for this repository")
	}
	b.cluster = current.Cluster.Name
	return nil
}

// One bounded binary-safe batch reads all YAML. No path is passed to Git
// as an argument and no file from the repository is checked out.
func (r Checkout) readBlobs(ctx context.Context, tracked map[string]string) (resources.Files, error) {
	files := resources.Files{}
	for name := range tracked {
		if name != "README.md" {
			files[name] = nil
		}
	}
	if len(files) == 0 || len(files) > resources.MaxFiles {
		return nil, errWorkspace
	}
	names := files.Names()
	var request bytes.Buffer
	for _, name := range names {
		request.WriteString(tracked[name] + "\n")
	}
	data, err := r.git(ctx, request.Bytes(), "cat-file", "--batch")
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		header, rest, found := bytes.Cut(data, []byte("\n"))
		size, ok := strings.CutPrefix(string(header), tracked[name]+" blob ")
		n, err := strconv.Atoi(size)
		if !found || !ok || err != nil || n <= 0 || n > resources.MaxResourceFile || n >= len(rest) || rest[n] != '\n' {
			return nil, errWorkspace
		}
		files[name] = rest[:n:n]
		data = rest[n+1:]
	}
	if len(data) != 0 {
		return nil, errWorkspace
	}
	return files, nil
}

// Prepare returns the complete diff, including context that may contain
// protected declarations. Callers must authorize what they expose.
func (b *Bare) Prepare(ctx context.Context, next resources.Files) ([]byte, error) {
	b.tree = ""
	target, err := instance.Draft(next)
	if err != nil || target.Cluster.Name != b.cluster || target.GitOps == nil || target.GitOps.Repository != b.remote.URL || !target.GitOps.SingleBranch() {
		return nil, errors.New("expected a valid proposal for the same cluster and repository")
	}
	r := b.repo
	if _, err = r.git(ctx, nil, "read-tree", r.commit); err != nil {
		return nil, err
	}
	tree, err := r.writeTree(ctx, "", maps.Clone(b.tracked), b.files, next)
	if err != nil {
		return nil, err
	}
	patch, err := r.diff(ctx, r.commit, tree)
	if err != nil {
		return nil, err
	}
	b.tree = tree
	if len(patch) == 0 {
		b.tree = r.commit
	}
	return patch, nil
}

// Publish consumes one prepared tree and never retries a write. A no-op
// confirms the remote revision without requiring a writer credential.
func (b *Bare) Publish(ctx context.Context, message string) (string, error) {
	tree := b.tree
	b.tree = ""
	if tree == "" {
		return "", errors.New("prepare the transaction before publishing")
	}
	r := b.repo
	if tree == r.commit {
		head, err := b.remote.Head(ctx)
		if err != nil {
			return "", err
		}
		if head != r.commit {
			return "", ErrRevision
		}
		return head, nil
	}
	if !validMessage(message) {
		return "", errors.New("invalid commit message")
	}
	oid, err := r.commitTree(ctx, tree, message)
	if err != nil {
		return "", err
	}
	if err = b.remote.publish(ctx, "git-writer", r.commit, oid); err != nil {
		return "", err
	}
	return oid, nil
}
