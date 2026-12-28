// Package git publishes the declarations in a Git commit.
package git

import (
	"context"
	"errors"
	"fmt"

	gogit "github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/config"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/client"
	"github.com/go-git/go-git/v6/plumbing/filemode"
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/go-git/go-git/v6/plumbing/transport"
	"github.com/go-git/go-git/v6/storage/memory"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/publish"
)

// Reconciler reads the named branch into memory. Reuse it across serial passes.
type Reconciler struct {
	Name, URL, Branch string
	Auth              client.HTTPAuth `json:"-"`
	CABundle          []byte

	store *memory.Storage
}

func (r *Reconciler) Reconcile(ctx context.Context) (base.Result, error) {
	if err := ctx.Err(); err != nil {
		return base.Result{}, err
	}
	branch := plumbing.NewBranchReferenceName(r.Branch)
	if r.Branch == "" || branch.Validate() != nil {
		return base.Result{}, errors.New("invalid Git branch")
	}
	u, err := transport.ParseURL(r.URL)
	if err != nil || r.URL == "" || (u.Scheme != "file" && u.Scheme != "https") ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return base.Result{}, errors.New("expected a Git repository path or HTTPS URL without embedded credentials")
	}

	if r.store == nil {
		r.store = memory.NewStorage()
	}
	opts := []client.Option{client.WithHTTPAuth(r.Auth)}
	if len(r.CABundle) != 0 {
		opts = append(opts, client.WithCABundle(r.CABundle))
	}
	remote := gogit.NewRemote(r.store, &config.RemoteConfig{URLs: []string{r.URL}})
	err = remote.FetchContext(ctx, &gogit.FetchOptions{
		RefSpecs:      []config.RefSpec{config.RefSpec("+" + branch + ":" + branch)},
		ClientOptions: opts, Tags: plumbing.NoTags, Depth: 1,
	})
	switch {
	case ctx.Err() != nil:
		return base.Result{}, ctx.Err()
	case errors.Is(err, transport.ErrAuthenticationRequired), errors.Is(err, transport.ErrAuthorizationFailed):
		return base.Result{State: base.Blocked, Message: "Git read denied for " + r.Name}, nil
	case err != nil && !errors.Is(err, gogit.NoErrAlreadyUpToDate):
		// Transport errors can echo the URL, headers or server response.
		return base.Result{}, fmt.Errorf("cannot fetch Git source %s", r.Name)
	}
	ref, err := r.store.Reference(branch)
	if err != nil {
		return base.Result{}, err
	}
	commit, err := object.GetCommit(r.store, ref.Hash())
	if err != nil {
		return base.Result{}, err
	}
	files, err := commit.Files()
	if err != nil {
		return base.Result{}, err
	}
	var declarations publish.Declarations
	err = files.ForEach(func(file *object.File) error {
		if err := ctx.Err(); err != nil || !publish.Select(file.Name) {
			return err
		}
		if !file.Mode.IsRegular() && file.Mode != filemode.Executable {
			return fmt.Errorf("%q: expected a regular file", file.Name)
		}
		data, err := file.Contents()
		if err != nil || int64(len(data)) != file.Size {
			return fmt.Errorf("cannot read %q", file.Name)
		}
		if err := declarations.Decode(data); err != nil {
			return fmt.Errorf("%q: %w", file.Name, err)
		}
		return nil
	})
	if err != nil {
		return base.Result{}, err
	}
	return publish.Apply(ctx, r.Name, declarations)
}
