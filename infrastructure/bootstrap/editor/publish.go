package editor

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"os"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/internal/review"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
	"github.com/theking90000/chomage/integrations/gitaccess"
)

type upstream interface {
	Head(context.Context) (string, error)
	Publish(context.Context, string, string) error
}

type transaction struct {
	checkout gitaccess.Checkout
	current  instance.Config
	remote   upstream
}

func proposal(ctx context.Context, ui review.Terminal, original resources.Files, c instance.Config, keys *profile.Session, kind string) (resources.Files, instance.Config, error) {
	var rotation *resources.Resource[coreapi.Key]
	files, next, err := instance.Transact(original, func(files resources.Files) error {
		return ui.Interactive(func(t review.Terminal) error {
			if kind == "key" {
				var err error
				rotation, err = form{t}.opaqueKey(ctx, files, keys, os.Stdin)
				return err
			}
			return form{t}.declare(ctx, files, c, keys, kind)
		})
	})
	if err != nil {
		return nil, c, err
	}
	if err = keys.CheckProposal(files, next, rotation); err != nil {
		return nil, c, err
	}
	return files, next, nil
}

// A create operation publishes one reviewed commit. Earlier manual commits
// belong to the user and must already be on the remote branch.
func (s *transaction) publish(ctx context.Context, ui review.Terminal, original, next resources.Files, desired instance.Config) error {
	previous := s.checkout.Revision()
	checkHead := func() error {
		head, err := s.remote.Head(ctx)
		if err != nil {
			return err
		}
		if head != previous {
			return gitaccess.ErrRevision
		}
		return ctx.Err()
	}
	if err := checkHead(); err != nil {
		return err
	}
	if maps.EqualFunc(original, next, bytes.Equal) {
		return s.checkout.Source(s.current, s.remote.Head).Verify(ctx)
	}
	repo, err := s.checkout.Commit(ctx, s.current, original, next, "Update "+desired.Cluster.Name+" resources", func(ctx context.Context, patch []byte) error {
		if err := ui.Interactive(func(t review.Terminal) error {
			return review.Git(ctx, t.Out, t.Line, patch, "Commit and push main to "+desired.GitOps.Repository+"?")
		}); err != nil {
			return err
		}
		return checkHead()
	})
	if err != nil {
		return err
	}
	s.checkout, s.current = repo, desired
	if err = repo.Clean(ctx, desired); err != nil {
		return err
	}
	if err = s.remote.Publish(ctx, previous, repo.Revision()); err != nil {
		return fmt.Errorf("local commit saved, use git push to publish it, %w", err)
	}
	if err = repo.Track(ctx, previous); err != nil {
		return err
	}
	fmt.Fprintf(ui.Out, "Published main %.12s\n", s.checkout.Revision())
	return s.checkout.Source(s.current, s.remote.Head).Verify(ctx)
}

func prepare(ctx context.Context, root string, c instance.Config, keys *profile.Session, ui review.Terminal, kind string) error {
	lock, err := gitaccess.LockCheckout(root)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = keys.Verify(root, c); err != nil {
		return err
	}
	original, err := resources.ReadFiles(root)
	if err != nil {
		return err
	}
	repo, err := gitaccess.OpenEditable(ctx, root, c)
	if err != nil {
		return err
	}
	next, desired, err := proposal(ctx, ui, original, c, keys, kind)
	if err != nil {
		return err
	}
	publisher, err := keys.Publisher()
	if err != nil {
		return err
	}
	remote := gitaccess.Remote{Directory: repo.Directory(), Profile: publisher, URL: c.GitOps.Repository}
	s := transaction{current: c, checkout: repo, remote: remote}
	return s.publish(ctx, ui, original, next, desired)
}
