package installation

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
	"github.com/theking90000/chomage/integrations/gitaccess"
)

type upstream interface {
	Head(context.Context) (string, error)
	Publish(context.Context, string, string, bool) error
}

// Source is the exact public intent and revision selected for this run.
// An installer can read remote main but cannot publish through this handle.
type Source struct {
	Desired  intent.Config
	checkout gitaccess.Checkout
	head     func(context.Context) (string, error)
}

func (s Source) Revision() string { return s.checkout.Revision() }

var errRevision = errors.New("local and remote main differ, synchronize the checkout or run chomage publish for local commits")

func (s Source) Verify(ctx context.Context) error {
	if err := s.checkout.Clean(ctx, s.Desired); err != nil {
		return err
	}
	head, err := s.head(ctx)
	if err != nil {
		return err
	}
	if head != s.Revision() {
		return errRevision
	}
	return ctx.Err()
}

// There is no state journal. Proposals are limited to declarations, real
// credentials and removal of the old Cluster.trust block. A live probe never
// calls this path.
func proposal(ctx context.Context, ui terminal, original intent.Files, c intent.Config, keys *profile.Session, kind string) (intent.Files, intent.Config, error) {
	files := maps.Clone(original)
	var err error
	switch {
	case len(c.Machines) == 0 && kind == "machine":
		c, err = ui.firstMachine(ctx, files, c)
	case kind != "":
		err = ui.interactive(func(t terminal) error {
			var e error
			c, e = t.declare(ctx, files, c, kind)
			return e
		})
	}
	if err != nil {
		return nil, c, err
	}
	if err := supported(c); err != nil {
		return nil, c, err
	}
	desired, ring, err := keys.Intent(ctx, c)
	if err != nil {
		return nil, c, err
	}
	allowed := c
	allowed.Cluster.Trust = intent.Trust{}
	allowed.Tunnel = desired.Tunnel
	if !reflect.DeepEqual(allowed, desired) {
		return nil, c, errors.New("credential proposal changed unrelated declarations")
	}
	if c.Cluster.Trust != (intent.Trust{}) {
		if err = files.Put("Cluster", c.Cluster.Name, intent.RootFile, desired.ClusterResource()); err != nil {
			return nil, c, err
		}
	}
	if !reflect.DeepEqual(c.Tunnel, desired.Tunnel) {
		if c.Tunnel == nil || desired.Tunnel == nil || c.Tunnel.Name != desired.Tunnel.Name {
			return nil, c, errors.New("unexpected Tunnel change")
		}
		if err = files.Put("Tunnel", c.Tunnel.Name, "", desired.Tunnel); err != nil {
			return nil, c, err
		}
	}
	if err = files.PutKeys(ring); err != nil {
		return nil, c, err
	}
	check, err := files.Draft()
	got, e := files.Keys()
	if err != nil || e != nil || !reflect.DeepEqual(check, desired) || !maps.Equal(got, ring) {
		return nil, c, errors.New("proposed YAML differs from the intended resources")
	}
	return files, desired, nil
}

// Review both already committed work and the proposed staging tree. Re-read
// the branch before creating a commit and again when publishing its exact ID.
func publish(ctx context.Context, s *Source, remote upstream, ui terminal, original, next intent.Files, desired intent.Config) error {
	previous, err := s.head(ctx)
	if err != nil {
		return err
	}
	ahead, err := s.checkout.ResumePublication(ctx, previous)
	if err != nil {
		return err
	}
	// A synchronized checkout with unchanged declarations needs no staging.
	if !ahead && maps.EqualFunc(original, next, bytes.Equal) && s.checkout.Clean(ctx, desired) == nil {
		return nil
	}
	var outgoing []byte
	if ahead {
		outgoing, err = s.checkout.Outgoing(ctx, previous)
		if err != nil {
			return err
		}
	}
	approve := func(ctx context.Context, patch []byte, question string) error {
		if err := ui.git(ctx, patch, question+" "+desired.GitOps.Repository+"?"); err != nil {
			return err
		}
		if current, err := s.head(ctx); err != nil || current != previous {
			return errRevision
		}
		return ctx.Err()
	}
	local := s.Revision()
	repo, err := s.checkout.Commit(ctx, s.Desired, original, next, "Update "+desired.Cluster.Name+" declarations and credentials", func(ctx context.Context, patch []byte) error {
		if ahead {
			patch = append(append(outgoing, []byte("\nNew changes\n")...), patch...)
		}
		return approve(ctx, patch, "Commit and push main to")
	})
	if err != nil {
		return err
	}
	if repo.Revision() == local && ahead {
		if err = approve(ctx, outgoing, "Push main to"); err != nil {
			return err
		}
	}
	s.checkout, s.Desired = repo, desired
	if repo.Revision() != previous {
		if err = repo.Clean(ctx, desired); err != nil {
			return err
		}
		if err = remote.Publish(ctx, previous, repo.Revision(), false); err != nil {
			return fmt.Errorf("local commit saved, rerun chomage publish to review publication, %w", err)
		}
		if err = repo.Track(ctx, previous); err != nil {
			return err
		}
		fmt.Fprintf(ui.out, "Published main %.12s\n", s.Revision())
	}
	return s.Verify(ctx)
}

func prepare(ctx context.Context, root string, c intent.Config, keys *profile.Session, ui terminal, kind string) (Source, error) {
	var s Source
	lock, err := lockCheckout(root)
	if err != nil {
		return s, err
	}
	defer lock.Close()
	if err = keys.Verify(root, c); err != nil {
		return s, err
	}
	original, err := intent.ReadFiles(root)
	if err != nil {
		return s, err
	}
	repo, err := gitaccess.OpenEditable(ctx, root, c)
	if err != nil {
		return s, err
	}
	next, desired, err := proposal(ctx, ui, original, c, keys, kind)
	if err != nil {
		return s, err
	}
	dir, err := keys.Publisher()
	if err != nil {
		return s, err
	}
	remote := gitaccess.Remote{Directory: repo.Directory(), Profile: dir, URL: c.GitOps.Repository}
	s = Source{Desired: c, checkout: repo, head: remote.Head}
	if err = publish(ctx, &s, remote, ui, original, next, desired); err != nil {
		return s, err
	}
	return s, keys.Verify(root, desired)
}
