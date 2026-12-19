package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/theking90000/chomage/integrations/kubernetes"
)

var errConcurrent = errors.New("resource changed concurrently, rerun bootstrap")

// Only wait on reads. A new HTTP repository index and a just-published
// Git revision can take a reconciliation interval to become available.
func (k client) awaitSources(ctx context.Context, a action) error {
	for {
		if !k.permitted(a) {
			return errRole
		}
		if err := k.approval.valid(k.config); err != nil {
			return err
		}
		if err := k.checkUID(ctx); err != nil {
			return err
		}
		wait := false
		for _, o := range k.desired() {
			if o.Kind != "HelmRepository" && o.Kind != "GitRepository" {
				continue
			}
			live, err := k.stable(ctx, o)
			if err != nil {
				return err
			}
			if remaining, err := inspect(o, live); err != nil || remaining != nil {
				return errConcurrent
			}
			wait = wait || !current(live, o.Kind, k.fluxRevision(k.revision))
		}
		if !wait {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
}

func (k client) stable(ctx context.Context, o kubernetes.Object) (kubernetes.Fields, error) {
	live, err := k.get(ctx, o)
	if err != nil {
		return nil, err
	}
	if k.uids[key(o)] != field(live, "metadata", "uid") {
		return nil, errConcurrent
	}
	return live, nil
}

// Recheck the namespace pair before each write. Before activation, require
// every other binding to be present, verified, and still the same object.
func (k client) dependencies(ctx context.Context, a action) error {
	found := false
	for _, o := range k.desired() {
		if key(o) == key(a.object) {
			found = reflect.DeepEqual(o, a.object)
			continue
		}
		bindingTarget := a.create && a.object.Kind == "RoleBinding" && o.Metadata.Name == a.object.Metadata.Name && (o.Kind == "Role" || o.Kind == "ServiceAccount")
		if !a.upgrade && !bindingTarget && !(a.create && a.object.Kind == "Kustomization") && o.Kind != "Namespace" {
			continue
		}
		live, err := k.stable(ctx, o)
		if err != nil {
			return err
		}
		if live == nil && a.object.Kind == "Namespace" {
			continue
		}
		if remaining, err := inspect(o, live); err != nil || remaining != nil {
			return errConcurrent
		}
		if a.upgrade && (o.Kind == "HelmRepository" || o.Kind == "GitRepository") && !current(live, o.Kind, k.fluxRevision(k.revision)) {
			return errSourcePending
		}
	}
	if !found || k.uids == nil {
		return errConcurrent
	}
	if a.upgrade || a.create && (a.object.Kind == "Role" || a.object.Kind == "RoleBinding" || a.object.Kind == "ServiceAccount" || a.object.Kind == "HelmRepository") {
		return k.guardBindings(ctx, []action{a})
	}
	return nil
}

func (k client) apply(ctx context.Context, a action) error {
	err := k.applyOnce(ctx, a)
	if !a.create || !errors.Is(err, errRequest) || ctx.Err() != nil || k.uids[key(a.object)] != "" {
		return err
	}
	// Reobserve once. stable requires the target to still be absent, and
	// submit rechecks the approved revision before a create-only POST.
	if retry := k.applyOnce(ctx, a); retry != nil {
		return fmt.Errorf("%v, recheck failed, %w", err, retry)
	}
	return nil
}

func (k client) applyOnce(ctx context.Context, a action) error {
	if err := k.approval.valid(k.config); err != nil {
		return err
	}
	if a.upgrade && !k.permitted(a) {
		return errRole
	}
	if err := k.checkUID(ctx); err != nil {
		return err
	}
	if err := k.dependencies(ctx, a); err != nil {
		return err
	}
	live, err := k.stable(ctx, a.object)
	if err != nil {
		return err
	}
	next, err := k.review(a.object, live)
	if err != nil {
		return err
	}
	if next == nil || !reflect.DeepEqual(a, *next) {
		return errConcurrent
	}
	return k.submit(ctx, a)
}

// submit revalidates the Git commit and cluster identity at dispatch. The
// caller has already checked the complete binding and operation-specific
// consent. Never replay a write here without observing the target again.
func (k client) submit(ctx context.Context, a action) error {
	payload, err := json.Marshal(a.object)
	if err != nil {
		return errors.New("invalid platform object")
	}
	args := []string{"create", "-f", "-", "--validate=strict"}
	if !a.create {
		payload, err = json.Marshal(a.patch)
		if err != nil {
			return errors.New("invalid patch")
		}
		group, _, _ := strings.Cut(a.object.APIVersion, "/")
		resource := strings.ToLower(a.object.Kind) + "." + group
		args = []string{"patch", resource, a.object.Metadata.Name, "--namespace", a.object.Metadata.Namespace, "--type=json", "--patch-file=/dev/stdin"}
	}
	defer clear(payload)
	args = append(args, "--field-manager="+manager, "--output=json", "--show-managed-fields")
	if k.verifyRevision == nil {
		return errConcurrent
	}
	if err := k.verifyRevision(ctx); err != nil {
		return err
	}
	if err := k.checkUID(ctx); err != nil {
		return err
	}
	if err := k.approval.valid(k.config); err != nil {
		return err
	}
	if a.upgrade && !k.permitted(a) {
		return errRole
	}
	b, err := k.kubectl(ctx, payload, args...)
	if err != nil {
		return fmt.Errorf("unconfirmed %s %s write, %w", a.object.Kind, a.object.Metadata.Name, err)
	}
	defer clear(b)
	var receipt kubernetes.Fields
	if json.Unmarshal(b, &receipt) != nil || !sameObject(a.object, receipt) {
		return errConcurrent
	}
	uid := field(receipt, "metadata", "uid")
	if !a.create && uid != a.uid {
		return errConcurrent
	}
	if changed, err := inspect(a.object, receipt); err != nil || changed != nil {
		return fmt.Errorf("unconfirmed %s write, inspect before retrying", a.object.Kind)
	}
	k.uids[key(a.object)] = uid
	actual, err := k.stable(ctx, a.object)
	if err != nil {
		return err
	}
	remaining, err := inspect(a.object, actual)
	if err != nil {
		return err
	}
	if remaining != nil {
		return fmt.Errorf("unconfirmed %s write, inspect before retrying", a.object.Kind)
	}
	return nil
}
