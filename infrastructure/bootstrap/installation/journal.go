// Package installation coordinates a single new control plane. The instance
// repository contains every durable input, including interrupted operations.
package installation

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/gitaccess"
)

type upstream interface {
	Head(context.Context) (string, error)
	Publish(context.Context, string, string, bool) error
}

type journal struct {
	checkout gitaccess.Checkout
	remote   upstream
}

var errRevision = errors.New("local or remote main changed, inspect the latest verified checkpoint before continuing")

func (j *journal) verify(ctx context.Context, c intent.Config) error {
	if err := j.checkout.Clean(ctx, c); err != nil {
		return err
	}
	head, err := j.remote.Head(ctx)
	if err != nil {
		return err
	}
	if head != j.checkout.Revision() {
		return errRevision
	}
	return ctx.Err()
}

// An interrupted push may leave a valid local commit. Publish it only with
// explicit approval. Reading back a prior reservation never authorizes its
// side effect. Only the invocation which made it can dispatch the effect.
func (j *journal) synchronize(ctx context.Context, c intent.Config, console terminal) error {
	previous, err := j.remote.Head(ctx)
	if err != nil {
		return err
	}
	ahead, err := j.checkout.Ahead(ctx, previous)
	if err != nil {
		return err
	}
	if !ahead {
		return j.verify(ctx, c)
	}
	description := fmt.Sprintf("Publish the complete committed changes on main to %s\nFrom %s to %s", c.GitOps.Repository, previous, j.checkout.Revision())
	if err = console.confirm(ctx, description, "publish "+c.Cluster.Name); err != nil {
		return err
	}
	return j.publish(ctx, c, previous)
}

func (j *journal) publish(ctx context.Context, c intent.Config, previous string) error {
	if err := j.checkout.Clean(ctx, c); err != nil {
		return err
	}
	if err := j.remote.Publish(ctx, previous, j.checkout.Revision(), false); err != nil {
		return fmt.Errorf("local checkpoint retained, no machine operation authorized by this push, %w", err)
	}
	if err := j.checkout.Track(ctx, previous); err != nil {
		return err
	}
	return j.verify(ctx, c)
}

// Only the first machine can be added here. Thereafter the validated public
// configuration must be byte-for-byte equivalent in meaning except for trust.
// Unrelated resources, filenames and neighbouring documents are preserved.
func resources(files intent.Files, before, after intent.Config, ring intent.Keyring) (intent.Files, error) {
	const failure = "checkpoint would change unrelated resources or identities"
	if len(after.Machines) != 1 || after.Cluster.Trust == (intent.Trust{}) {
		return nil, errors.New(failure)
	}
	allowed := before
	allowed.Cluster.Trust = after.Cluster.Trust
	next := maps.Clone(files)
	if len(before.Machines) == 0 && before.Cluster.Trust == (intent.Trust{}) && after.Cluster.Trust.Pending == intent.Prepared {
		allowed.Machines = after.Machines
		name := after.Names()[0]
		path := name + ".yaml"
		for i := 1; next[path] != nil; i++ {
			path = fmt.Sprintf("%s-%d.yaml", name, i)
		}
		if err := next.Put("Machine", name, path, after.Machines[name]); err != nil {
			return nil, err
		}
	}
	if !reflect.DeepEqual(after, allowed) {
		return nil, errors.New(failure)
	}
	old, err := files.Keyring(before.Cluster.Name)
	if err != nil || old == nil || !maps.Equal(old.PublicKeys, ring.PublicKeys) || old.SOPSRecipient != ring.SOPSRecipient || old.Encrypted == ring.Encrypted {
		return nil, errors.New("checkpoint must preserve the enrolled identities and update the encrypted Keyring")
	}
	if err = next.Put("Cluster", after.Cluster.Name, intent.RootFile, after.ClusterResource()); err != nil {
		return nil, err
	}
	if err = next.Put("Keyring", after.Cluster.Name, intent.KeysFile, ring); err != nil {
		return nil, err
	}
	actual, e := next.Draft()
	stored, k := next.Keyring(after.Cluster.Name)
	if e != nil || k != nil || !reflect.DeepEqual(actual, after) || !reflect.DeepEqual(stored, &ring) {
		return nil, errors.New(failure)
	}
	return next, nil
}

func (j *journal) record(ctx context.Context, before, after intent.Config, ring intent.Keyring) error {
	if err := j.verify(ctx, before); err != nil {
		return err
	}
	files, err := intent.ReadFiles(j.checkout.Directory())
	if err != nil {
		return err
	}
	next, err := resources(files, before, after, ring)
	if err != nil {
		return err
	}
	phase := after.Cluster.Trust.Pending
	if phase == "" {
		phase = "ready"
	}
	previous := j.checkout.Revision()
	updated, err := j.checkout.Checkpoint(ctx, before, next, "Record "+after.Cluster.Name+" control plane checkpoint "+phase)
	if err != nil {
		return err
	}
	if updated.Revision() == previous {
		return errRevision
	}
	j.checkout = updated
	return j.publish(ctx, after, previous)
}
