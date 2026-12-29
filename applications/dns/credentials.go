package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
)

var secrets = schema.GroupVersionResource{Version: "v1", Resource: "secrets"}

const credentialPrefix = "credentials.chomage.dev/"

// Credential names can exceed the annotation key limit. Keep the chart's
// original key format so an upgrade can reuse matching projections.
func credentialKey(name string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(name)))[:40]
}

func providerKey(key string) bool {
	if len(key) != 40 {
		return false
	}
	_, err := hex.DecodeString(key)
	return err == nil
}

// DNS owns requests on its dedicated Secret. The operator's Secret reconciler
// fills the requested keys and rotates the values independently.
func (c reconciler) project(ctx context.Context, list []u.Unstructured) (*u.Unstructured, error) {
	want := map[string]string{}
	for i := range list {
		d := &list[i]
		name := field(d, "spec", "credentials")
		if d.GetDeletionTimestamp() == nil && len(validation.IsDNS1123Subdomain(name)) == 0 {
			want[credentialKey(name)] = name
		}
	}
	api := c.client.Resource(secrets).Namespace(c.namespace)
	secret, err := api.Get(ctx, c.secret, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("get Secret %s/%s: %s", c.namespace, c.secret, apierrors.ReasonForError(err))
	}
	if secret.GetDeletionTimestamp() != nil {
		return nil, fmt.Errorf("Secret %s/%s is terminating", c.namespace, c.secret)
	}
	current := secret.GetAnnotations()
	annotations, remove := map[string]any{}, map[string]any{}
	for key, name := range want {
		if current[credentialPrefix+key] != name {
			annotations[credentialPrefix+key] = name
		}
	}
	for a := range current {
		if key, ok := strings.CutPrefix(a, credentialPrefix); ok && providerKey(key) && want[key] == "" {
			annotations[a] = nil
		}
	}
	// Never reuse unverified data after a reference change. Also clear
	// orphaned keys when Helm removes legacy annotations on upgrade.
	data, _, _ := u.NestedFieldNoCopy(secret.Object, "data")
	values, _ := data.(map[string]any)
	for key := range values {
		if providerKey(key) && (want[key] == "" || current[credentialPrefix+key] != want[key]) {
			remove[key] = nil
		}
	}
	if len(annotations) == 0 && len(remove) == 0 {
		return secret, nil
	}
	patch, err := json.Marshal(map[string]any{
		"metadata": map[string]any{"resourceVersion": secret.GetResourceVersion(), "annotations": annotations},
		"data":     remove,
	})
	if err != nil {
		return nil, err
	}
	secret, err = api.Patch(ctx, c.secret, types.MergePatchType, patch, metav1.PatchOptions{})
	if err != nil {
		return nil, fmt.Errorf("patch Secret %s/%s: %s", c.namespace, c.secret, apierrors.ReasonForError(err))
	}
	return secret, nil
}

func (c reconciler) publish(ctx context.Context, z zone, secret *u.Unstructured) string {
	if len(validation.IsDNS1123Subdomain(z.Credential)) != 0 {
		return "InvalidCredential"
	}
	key := credentialKey(z.Credential)
	if secret == nil || field(secret, "metadata", "annotations", credentialPrefix+key) != z.Credential {
		return "CredentialUnavailable"
	}
	encoded := field(secret, "data", key)
	if encoded == "" {
		return "CredentialUnavailable"
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	defer clear(data)
	if err != nil {
		return "InvalidCredential"
	}
	return c.run(ctx, z, data)
}
