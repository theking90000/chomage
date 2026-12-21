package delivery

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/theking90000/chomage/integrations/flux/source"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

// Bootstrap records the generation it verified. Always compare actual
// grants, including on a second pass with an unchanged status.
func (k client) recordAccessStatus(ctx context.Context) error {
	var objects []kubernetes.Object
	for _, name := range slices.Sorted(maps.Keys(k.config.KubernetesAccess)) {
		objects = append(objects, accessDeclaration(k.config, name))
	}
	if len(objects) == 0 {
		return nil
	}
	current, err := k.readAll(ctx, objects)
	if err != nil {
		return err
	}
	grants, err := k.grantInventory(ctx)
	if err != nil {
		return err
	}
	for i, o := range objects {
		live := current[i]
		uid, err := accessUID(o, live)
		if err != nil {
			return err
		}
		if uid == "" {
			return errConcurrent
		}
		if err := k.confirmUser(o.Metadata.Name, uid, grants); err != nil {
			return err
		}
		generation, ok := child(live, "metadata")["generation"].(float64)
		if !ok || generation < 1 || generation != float64(int64(generation)) {
			return errConcurrent
		}
		condition := metav1.Condition{
			Type: "Verified", Status: metav1.ConditionTrue, ObservedGeneration: int64(generation),
			Reason: "GrantsVerified", Message: "Bootstrap verified the grants for this generation",
		}
		changed, err := source.SetCondition(live, condition)
		if err != nil {
			return err
		}
		if !changed {
			continue
		}
		body, err := json.Marshal(append(conditional(o, live).patch,
			kubernetes.Fields{"op": "test", "path": "/metadata/generation", "value": generation},
			kubernetes.Fields{"op": "add", "path": "/status", "value": live["status"]}))
		if err != nil {
			return err
		}
		if err := k.checkScope(); err != nil {
			return err
		}
		if err := k.checkDispatch(ctx); err != nil {
			return err
		}
		path := collection(o) + "/" + o.Metadata.Name + "/status?fieldManager=" + manager + "&fieldValidation=Strict"
		if _, err := k.call(ctx, "PATCH", path, body); err != nil {
			return fmt.Errorf("unconfirmed KubernetesAccess %s status write, %w", o.Metadata.Name, err)
		}
		actual, err := k.get(ctx, o)
		if err != nil {
			return err
		}
		if observed, err := accessUID(o, actual); err != nil || observed != uid || child(actual, "metadata")["generation"] != generation {
			return errConcurrent
		}
		if changed, err := source.SetCondition(actual, condition); err != nil || changed {
			return fmt.Errorf("KubernetesAccess %s status write unconfirmed", o.Metadata.Name)
		}
	}
	return nil
}
