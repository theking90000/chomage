package installation

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
	"github.com/theking90000/chomage/integrations/gitaccess"
)

type upstream interface {
	Publish(context.Context, string, string) error
}

// Source is the exact public intent and revision selected for this run.
// An installer can read remote main but cannot publish through this handle.
type Source struct {
	Desired  intent.Config
	checkout gitaccess.Checkout
	head     func(context.Context) (string, error)
}

func (s Source) Revision() string { return s.checkout.Revision() }

var errRevision = errors.New("local and remote main differ, synchronize the checkout with git pull or git push")

// Clean checks the exact local snapshot without contacting the remote.
func (s Source) Clean(ctx context.Context) error {
	return s.checkout.Clean(ctx, s.Desired)
}

func (s Source) Verify(ctx context.Context) error {
	if err := s.Clean(ctx); err != nil {
		return err
	}
	head, err := s.head(ctx)
	if err != nil {
		return err
	}
	if head != s.Revision() {
		if head == "" {
			return fmt.Errorf("remote main is missing, %w", errRevision)
		}
		return fmt.Errorf("local %.12s, remote %.12s, %w", s.Revision(), head, errRevision)
	}
	return ctx.Err()
}

func proposal(ctx context.Context, ui terminal, original intent.Files, c intent.Config, keys *profile.Session, kind string) (intent.Files, intent.Config, error) {
	files := maps.Clone(original)
	if err := ui.interactive(func(t terminal) error { return t.declare(ctx, files, c, keys, kind) }); err != nil {
		return nil, c, err
	}
	next, err := files.Draft()
	if err != nil {
		return nil, c, err
	}
	if err = keys.CheckProposal(files, next); err != nil {
		return nil, c, err
	}
	return files, next, nil
}

// A create operation publishes one reviewed commit. Earlier manual commits
// belong to the user and must already be on the remote branch.
func publish(ctx context.Context, s *Source, remote upstream, ui terminal, original, next intent.Files, desired intent.Config) error {
	previous := s.Revision()
	checkHead := func() error {
		head, err := s.head(ctx)
		if err != nil {
			return err
		}
		if head != previous {
			return errRevision
		}
		return ctx.Err()
	}
	if err := checkHead(); err != nil {
		return err
	}
	if maps.EqualFunc(original, next, bytes.Equal) {
		return s.Verify(ctx)
	}
	repo, err := s.checkout.Commit(ctx, s.Desired, original, next, "Update "+desired.Cluster.Name+" resources", func(ctx context.Context, patch []byte) error {
		if err := ui.git(ctx, patch, "Commit and push main to "+desired.GitOps.Repository+"?"); err != nil {
			return err
		}
		return checkHead()
	})
	if err != nil {
		return err
	}
	s.checkout, s.Desired = repo, desired
	if err = repo.Clean(ctx, desired); err != nil {
		return err
	}
	if err = remote.Publish(ctx, previous, repo.Revision()); err != nil {
		return fmt.Errorf("local commit saved, use git push to publish it, %w", err)
	}
	if err = repo.Track(ctx, previous); err != nil {
		return err
	}
	fmt.Fprintf(ui.out, "Published main %.12s\n", s.Revision())
	return s.Verify(ctx)
}

func prepare(ctx context.Context, root string, c intent.Config, keys *profile.Session, ui terminal, kind string) error {
	lock, err := lockCheckout(root)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = keys.Verify(root, c); err != nil {
		return err
	}
	original, err := intent.ReadFiles(root)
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
	dir, err := keys.Publisher()
	if err != nil {
		return err
	}
	remote := gitaccess.Remote{Directory: repo.Directory(), Profile: dir, URL: c.GitOps.Repository}
	s := Source{Desired: c, checkout: repo, head: remote.Head}
	return publish(ctx, &s, remote, ui, original, next, desired)
}
