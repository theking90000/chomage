// Package installation coordinates one machine installation at a time. The instance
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
	ahead, err := j.checkout.ResumePublication(ctx, previous)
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

var errCheckpoint = errors.New("checkpoint would change unrelated resources or identities")

// Derive the only allowed inventory change from the prior document set:
// fill one declaration, append one public peer, retain all other machines.
// Enrollment cannot introduce a Machine absent from the reviewed draft.
func recordEnrollment(next intent.Files, allowed *intent.Config, after intent.Config) error {
	name := after.InstallTarget()
	initial := allowed.Cluster.Trust == (intent.Trust{})
	if !initial {
		expect := allowed.Cluster.Trust
		expect.Pending, expect.Joining = intent.Prepared, allowed.InstallTarget()
		if expect != after.Cluster.Trust || after.Tunnel == nil || name == "" {
			return errCheckpoint
		}
	} else if after.Cluster.Trust.Joining != "" || after.Cluster.Trust.SystemUID != "" {
		return errCheckpoint
	}
	actual := after.Machines[name]
	request, declared := allowed.Machines[name]
	if !declared || name != allowed.InstallTarget() {
		return errCheckpoint
	}
	if !reflect.DeepEqual(request, actual) {
		if !request.MatchesDiscovery(name, actual) {
			return errCheckpoint
		}
		allowed.Machines = maps.Clone(allowed.Machines)
		allowed.Machines[name] = actual
		if err := next.Put("Machine", name, "", actual); err != nil {
			return err
		}
	}
	if t := allowed.Tunnel; t != nil {
		if after.Tunnel == nil || initial != (t.Hub == name) {
			return errCheckpoint
		}
		peer := after.Tunnel.Peers[name]
		expected, err := t.WithPeer(name, peer.PublicKey, peer.Source)
		if err != nil {
			return errCheckpoint
		}
		if initial {
			// A new Tunnel always reserves a distinct operator peer. The
			// validated draft and encrypted Key resources constrain its identity.
			if after.Tunnel.Operator == nil {
				return errCheckpoint
			}
			operator := *after.Tunnel.Operator
			expected.Operator = &operator
		}
		if !reflect.DeepEqual(expected, after.Tunnel) {
			return errCheckpoint
		}
		allowed.Tunnel = expected
		return next.Put("Tunnel", t.Name, "", expected)
	}
	return nil
}

func resources(files intent.Files, before, after intent.Config, ring intent.KeySet) (intent.Files, error) {
	if after.ValidateCredentials() != nil {
		return nil, errCheckpoint
	}
	allowed := before
	next := maps.Clone(files)
	prev, current := before.Cluster.Trust, after.Cluster.Trust
	switch {
	case prev.Pending == "" && current.Pending == intent.Prepared:
		if err := recordEnrollment(next, &allowed, after); err != nil {
			return nil, err
		}
	case prev.Pending == intent.Installing && prev == current:
		// An explicitly approved retry on the same Debian guest requires a fresh ciphertext reservation.
	case !prev.CanAdvance(current):
		return nil, errCheckpoint
	}
	allowed.Cluster.Trust = current
	if !reflect.DeepEqual(after, allowed) {
		return nil, errCheckpoint
	}
	old, err := files.Keys()
	if err != nil || old == nil || old["recovery"].Encrypted == ring["recovery"].Encrypted {
		return nil, errors.New("checkpoint requires a fresh authenticated recovery Key")
	}
	for role, previous := range old {
		updated, ok := ring[role]
		if !ok || previous.PublicKey != updated.PublicKey || (role != "recovery" && role != "talos-client" && role != "kubernetes-client" && previous != updated) {
			return nil, errors.New("checkpoint must preserve existing private identities")
		}
	}
	if err = next.Put("Cluster", after.Cluster.Name, intent.RootFile, after.ClusterResource()); err != nil {
		return nil, err
	}
	if err = next.PutKeys(ring); err != nil {
		return nil, err
	}
	actual, e := next.Draft()
	stored, k := next.Keys()
	if e != nil || k != nil || !reflect.DeepEqual(actual, after) || !maps.Equal(stored, ring) {
		return nil, errCheckpoint
	}
	return next, nil
}

func (j *journal) record(ctx context.Context, before, after intent.Config, ring intent.KeySet) error {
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
	name := before.InstallTarget()
	if name == "" {
		name = after.InstallTarget()
	}
	updated, err := j.checkout.Checkpoint(ctx, before, next, "Record "+after.Cluster.Name+" machine "+name+" checkpoint "+phase)
	if err != nil {
		return err
	}
	if updated.Revision() == previous {
		return errRevision
	}
	j.checkout = updated
	return j.publish(ctx, after, previous)
}
