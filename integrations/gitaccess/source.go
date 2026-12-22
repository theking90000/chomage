package gitaccess

import (
	"context"
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"os"

	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
)

// LockCheckout serializes local edits and installation in this directory.
func LockCheckout(root string) (*os.File, error) {
	lock, err := os.OpenFile(root, os.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, errors.New("use the instance checkout root")
	}
	if unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		lock.Close()
		return nil, errors.New("another operation owns this checkout")
	}
	return lock, nil
}

// Source is the exact public intent and revision selected for this run.
// An installer can read remote main but cannot publish through this handle.
type Source struct {
	Desired  instance.Config
	checkout Checkout
	head     func(context.Context) (string, error)
}

// Source binds the validated declarations to a snapshot and a remote read.
func (r Checkout) Source(c instance.Config, head func(context.Context) (string, error)) Source {
	return Source{Desired: c, checkout: r, head: head}
}

func (s Source) Directory() string { return s.checkout.Directory() }
func (s Source) Revision() string  { return s.checkout.Revision() }

var ErrRevision = errors.New("local and remote main differ, synchronize the checkout with git pull or git push")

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
			return fmt.Errorf("remote main is missing, %w", ErrRevision)
		}
		return fmt.Errorf("local %.12s, remote %.12s, %w", s.Revision(), head, ErrRevision)
	}
	return ctx.Err()
}
