package delivery

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/distribution"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/flux/source"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func (k client) credentialSpace(name string) kubernetes.Object {
	return flux.Owned(k.config, []kubernetes.Object{flux.CredentialNamespace(name)})[0]
}

// A different Key, package, release spec or Application identity ends the
// old consumer's authority. Rotating bytes under the same name is different:
// first stage that revision, then stop the Pod to replace its immutable mount.
func (k client) superseded(ctx context.Context, b consumer) (bool, error) {
	if k.config.KeyDeliveries[b.Key].Application != b.Application {
		return true, nil
	}
	g, err := k.selectedRelease(b.Application, b.UID)
	if err != nil {
		return false, err
	}
	if g.digest != b.Digest || g.spec != b.Spec {
		return true, nil
	}
	target := kubernetes.Resource(distribution.APIVersion("Application"), "Application", coreapi.DefaultWorkloads, b.Application, nil)
	app, err := k.get(ctx, target)
	if err != nil {
		return false, err
	}
	if app == nil {
		// A missing API can also return 404. Require a complete collection
		// before treating an unchanged declaration as a deleted identity.
		applications, err := k.list(ctx, target.APIVersion, target.Kind, collection(target))
		if err != nil {
			return false, err
		}
		for _, item := range applications {
			if field(item, "metadata", "name") == b.Application {
				return false, errConcurrent
			}
		}
		return true, nil
	}
	if !source.SyncedBy(app, flux.Binding, coreapi.DefaultSync) {
		return false, errConsumer
	}
	return field(app, "metadata", "uid") != b.UID, nil
}

func (k client) withdrawSupersededConsumers(ctx context.Context, planOnly bool, out *Result) error {
	names, err := k.credentialNames(ctx)
	if err != nil {
		return err
	}
	for _, name := range names {
		space := k.credentialSpace(name)
		if k.uids[key(space)] == "" {
			continue
		}
		s, err := k.observeCredential(ctx, space)
		if err != nil {
			return err
		}
		if s.terminating {
			out.Pending = "Key/" + name + " " + waitForExit + ", rerun chomage"
			continue
		}
		if s.pod.uid == "" {
			continue
		}
		obsolete, err := k.superseded(ctx, s.active)
		if err != nil {
			return err
		}
		if !obsolete {
			continue
		}
		out.Proposed = append(out.Proposed, "stop "+s.active.describe())
		out.Credentials = append(out.Credentials, CredentialStatus{consumer: s.active, Namespace: space.Metadata.Name})
		out.Pending = "Withdrawing superseded credential consumers, rerun chomage after graceful termination"
		if planOnly {
			continue
		}
		if err := k.checkSource(ctx); err != nil {
			return err
		}
		obsolete, err = k.superseded(ctx, s.active)
		if err != nil || !obsolete {
			return errConcurrent
		}
		if err := k.requestWithdrawal(ctx, s.pod); err != nil {
			return err
		}
		out.Applied = append(out.Applied, "requested graceful deletion of "+key(s.pod.object))
	}
	return nil
}

// Check every retained namespace again immediately before opening a gate.
// This also covers a Key change while a previous withdrawal is in flight.
func (k client) exclusiveConsumer(ctx context.Context, b consumer) error {
	names, err := k.credentialNames(ctx)
	if err != nil {
		return err
	}
	for _, name := range names {
		if name == b.Key {
			continue
		}
		s, err := k.observeCredential(ctx, k.credentialSpace(name))
		if err != nil {
			return err
		}
		if s.terminating || s.active.Application == b.Application {
			return fmt.Errorf("wait for the previous credential consumer for Application/%s to exit", b.Application)
		}
	}
	return nil
}

// Switching to another Key can move the same consumer to another
// namespace. Retain its old projection until consumption is confirmed there.
func (k client) replacementConsumed(ctx context.Context, o kubernetes.Object) (bool, error) {
	var previous consumer
	if json.Unmarshal([]byte(o.Metadata.Annotations[credentialBinding]), &previous) != nil {
		return false, errConsumer
	}
	for name, request := range k.config.KeyDeliveries {
		if request.Application != previous.Application || name == previous.Key {
			continue
		}
		b, err := k.selectedConsumer(ctx, name)
		if err != nil {
			return false, err
		}
		s, err := k.observeCredential(ctx, k.credentialSpace(name))
		if err != nil || s.active != b || !s.ready || s.secrets[b.secretName()].uid == "" {
			return false, err
		}
		return true, k.project(ctx, b, false)
	}
	return true, nil
}
