// Package git publishes declarations from a local Git commit.
package git

import (
	"cmp"
	"context"
	"crypto/sha256"
	"fmt"
	"path/filepath"

	gogit "github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/filemode"
	"github.com/go-git/go-git/v6/plumbing/object"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/publish"
)

type Reconciler struct{ Dir, Commit string }

func (r Reconciler) Reconcile(ctx context.Context) (base.Result, error) {
	dir, err := filepath.Abs(r.Dir)
	if err != nil {
		return base.Result{}, err
	}
	repo, err := gogit.PlainOpen(dir)
	if err != nil {
		return base.Result{}, err
	}
	defer repo.Close()

	hash, err := repo.ResolveRevision(plumbing.Revision(cmp.Or(r.Commit, "HEAD")))
	if err != nil {
		return base.Result{}, err
	}
	commit, err := repo.CommitObject(*hash)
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
		return declarations.Decode(data)
	})
	if err != nil {
		return base.Result{}, err
	}

	owner := fmt.Sprintf("git-%x", sha256.Sum224([]byte(dir)))
	return publish.Apply(ctx, owner, declarations)
}
