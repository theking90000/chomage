package main

import (
	"context"
	"fmt"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
)

const denyName = "chomage-sso-deny"

// Run only in Helm's bounded pre-delete Job. Leave upstream finalizers and
// the account in SQLite intact. A failed hook stops the uninstall.
func cleanup(ctx context.Context, api dynamic.Interface, ns, release string) error {
	for _, target := range []struct {
		res  resource
		name string
	}{{policies, denyName}, {accounts, adminName}} {
		client := api.Resource(target.res).Namespace(ns)
		err := wait.PollUntilContextCancel(ctx, time.Second, true, func(ctx context.Context) (bool, error) {
			obj, err := client.Get(ctx, target.name, meta.GetOptions{})
			if apierrors.IsNotFound(err) {
				return true, nil
			}
			if err != nil {
				return false, err
			}
			a := obj.GetAnnotations()
			if release == "" || a["meta.helm.sh/release-name"] != release || a["meta.helm.sh/release-namespace"] != ns || a["pocketid.internal/delete-from-pocket-id"] == "true" {
				return false, fmt.Errorf("unsafe ownership or deletion policy")
			}
			if obj.GetDeletionTimestamp() != nil {
				return false, nil
			}
			uid, rv := obj.GetUID(), obj.GetResourceVersion()
			err = client.Delete(ctx, target.name, meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &uid, ResourceVersion: &rv}})
			if apierrors.IsNotFound(err) {
				return true, nil
			}
			return false, err
		})
		if err != nil {
			return fmt.Errorf("clean up %s/%s: %w", target.res.Resource, target.name, err)
		}
	}
	return nil
}
