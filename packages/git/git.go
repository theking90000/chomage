// Package git publishes resource declarations from one committed Git tree.
package git

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path"
	"path/filepath"
	"strings"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/go-git/go-git/v5/storage/memory"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/publish"
)

// Reconciler reads a branch of an HTTPS remote or an absolute local repository
// path. Name is the stable owner of the declarations in Directory.
// Reuse a reconciler across serial passes.
type Reconciler struct {
	Name      string
	URL       string
	Branch    string
	Directory string
	Auth      githttp.AuthMethod `json:"-"`
	CABundle  []byte

	last *object.Commit
}

func (r *Reconciler) Reconcile(ctx context.Context) (base.Result, error) {
	if err := ctx.Err(); err != nil {
		return base.Result{}, err
	}
	if !filepath.IsAbs(r.URL) {
		u, err := url.Parse(r.URL)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return base.Result{}, errors.New("expected an absolute repository path or HTTPS URL without embedded credentials")
		}
	}
	branch := plumbing.NewBranchReferenceName(r.Branch)
	if r.Branch == "" || branch.Validate() != nil || !fs.ValidPath(r.Directory) {
		return base.Result{}, errors.New("invalid Git branch or directory")
	}
	commit, err := r.revision(ctx, branch)
	if err != nil {
		switch {
		case ctx.Err() != nil:
			return base.Result{}, ctx.Err()
		case errors.Is(err, transport.ErrAuthenticationRequired), errors.Is(err, transport.ErrAuthorizationFailed):
			return base.Result{State: base.Blocked, Message: "Git read denied for " + r.Name}, nil
		default:
			// Transport errors can echo the URL, headers or server response.
			return base.Result{}, fmt.Errorf("cannot read Git source %s", r.Name)
		}
	}

	tree, err := commit.Tree()
	if err == nil && r.Directory != "." {
		tree, err = tree.Tree(r.Directory)
	}
	if err != nil {
		return base.Result{}, fmt.Errorf("cannot read directory for Git source %s", r.Name)
	}
	objects, err := declarations(ctx, tree)
	if err != nil {
		return base.Result{}, err
	}
	return publish.Apply(ctx, r.Name, objects)
}

// The go-git file iterator can signal EOF for an unreadable subtree.
// Visit directories explicitly so a partial tree can never authorize removal.
func declarations(ctx context.Context, tree *object.Tree) ([]unstructured.Unstructured, error) {
	var objects []unstructured.Unstructured
	for _, entry := range tree.Entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if entry.Mode == filemode.Dir {
			sub, err := tree.Tree(entry.Name)
			if err != nil {
				return nil, fmt.Errorf("cannot read Git subtree %q", entry.Name)
			}
			nested, err := declarations(ctx, sub)
			if err != nil {
				return nil, fmt.Errorf("%q: %w", entry.Name, err)
			}
			objects = append(objects, nested...)
			continue
		}
		if ext := path.Ext(entry.Name); ext != ".yaml" && ext != ".yml" {
			continue
		}
		if entry.Mode != filemode.Regular && entry.Mode != filemode.Executable {
			return nil, fmt.Errorf("%q: expected a regular file", entry.Name)
		}
		file, err := tree.TreeEntryFile(&entry)
		if err != nil {
			return nil, fmt.Errorf("cannot open %q", entry.Name)
		}
		data, err := file.Contents()
		if err != nil || int64(len(data)) != file.Size {
			return nil, fmt.Errorf("cannot read %q", entry.Name)
		}
		docs, err := publish.YAML(strings.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("%q: %w", entry.Name, err)
		}
		objects = append(objects, docs...)
	}
	return objects, nil
}

func (r *Reconciler) revision(ctx context.Context, branch plumbing.ReferenceName) (*object.Commit, error) {
	if filepath.IsAbs(r.URL) {
		repo, err := gogit.PlainOpen(r.URL)
		if err != nil {
			return nil, err
		}
		return tip(repo, branch)
	}

	store := memory.NewStorage()
	// Never fall back to a cached commit when the branch cannot be observed.
	if r.last != nil {
		remote := gogit.NewRemote(store, &config.RemoteConfig{URLs: []string{r.URL}})
		refs, err := remote.ListContext(ctx, &gogit.ListOptions{Auth: r.Auth, CABundle: r.CABundle})
		if err != nil {
			return nil, err
		}
		for _, ref := range refs {
			if ref.Name() == branch && ref.Hash() == r.last.Hash {
				return r.last, nil
			}
		}
	}
	repo, err := gogit.CloneContext(ctx, store, nil, &gogit.CloneOptions{
		URL: r.URL, Auth: r.Auth, CABundle: r.CABundle,
		ReferenceName: branch, SingleBranch: true, Depth: 1, Tags: gogit.NoTags,
	})
	if err != nil {
		return nil, err
	}
	r.last, err = tip(repo, branch)
	return r.last, err
}

func tip(repo *gogit.Repository, branch plumbing.ReferenceName) (*object.Commit, error) {
	ref, err := repo.Reference(branch, true)
	if err != nil {
		return nil, err
	}
	return repo.CommitObject(ref.Hash())
}
