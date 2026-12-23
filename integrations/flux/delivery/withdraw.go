package delivery

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/theking90000/chomage/integrations/kubernetes"
)

// Never delete a namespace or cascade through unrelated resources. Bind
// each withdrawal to the exact managed object observed during planning.
func (k client) requestWithdrawal(ctx context.Context, a action) error {
	if err := k.checkDispatch(ctx); err != nil {
		return err
	}
	live, err := k.stable(ctx, a.object)
	if err != nil {
		return err
	}
	if live == nil || field(live, "metadata", "resourceVersion") != a.resourceVersion {
		return errConcurrent
	}
	payload, err := json.Marshal(kubernetes.Fields{"apiVersion": "v1", "kind": "DeleteOptions", "preconditions": kubernetes.Fields{"uid": a.uid, "resourceVersion": a.resourceVersion}})
	if err != nil {
		return err
	}
	path := collection(a.object) + "/" + a.object.Metadata.Name
	if err := k.checkScope(); err != nil {
		return err
	}
	reply, err := k.call(ctx, "DELETE", path, payload)
	clear(reply)
	if err != nil {
		return fmt.Errorf("unconfirmed removal of %s, %w", key(a.object), err)
	}
	return nil
}

func (k client) withdraw(ctx context.Context, a action) error {
	if err := k.requestWithdrawal(ctx, a); err != nil {
		return err
	}
	remaining, err := k.get(ctx, a.object)
	if err != nil {
		return err
	}
	if remaining != nil {
		return fmt.Errorf("unconfirmed removal of %s, rerun bootstrap", key(a.object))
	}
	delete(k.uids, key(a.object))
	return nil
}
