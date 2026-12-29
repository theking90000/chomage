package main

import (
	"context"
	"encoding/base64"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
)

var secrets = schema.GroupVersionResource{Version: "v1", Resource: "secrets"}

const providerAnnotation = "credentials.chomage.dev/provider"

// The Domain owns the Secret. DNS declares the reference and the operator
// supplies data.provider. Wait for a fresh read after every declaration change.
func (c reconciler) publish(ctx context.Context, d *u.Unstructured, z zone) (string, error) {
	if len(validation.IsDNS1123Subdomain(z.Credential)) != 0 {
		return "InvalidCredential", nil
	}
	name := "dns-" + z.Name
	if len(name) > validation.DNS1123SubdomainMaxLength {
		name = "dns-" + string(d.GetUID())
	}
	api := c.client.Resource(secrets).Namespace(c.namespace)
	failure := func(op string, err error) (string, error) {
		// API errors can include the Secret body.
		return "CredentialUnavailable", fmt.Errorf("%s Secret %s/%s: %s", op, c.namespace, name, apierrors.ReasonForError(err))
	}
	s, err := api.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		s = &u.Unstructured{}
		s.SetAPIVersion("v1")
		s.SetKind("Secret")
		s.SetNamespace(c.namespace)
		s.SetName(name)
		s.SetAnnotations(map[string]string{providerAnnotation: z.Credential})
		s.SetOwnerReferences([]metav1.OwnerReference{{
			APIVersion: d.GetAPIVersion(), Kind: d.GetKind(), Name: z.Name, UID: d.GetUID(), Controller: new(true),
		}})
		if _, err := api.Create(ctx, s, metav1.CreateOptions{}); err != nil {
			return failure("create", err)
		}
		return "CredentialUnavailable", nil
	}
	if err != nil {
		return failure("get", err)
	}
	if s.GetDeletionTimestamp() != nil {
		return "CredentialUnavailable", nil
	}
	if !metav1.IsControlledBy(s, d) {
		return "CredentialUnavailable", fmt.Errorf("Secret %s/%s is not owned by Domain/%s", c.namespace, name, z.Name)
	}
	if s.GetAnnotations()[providerAnnotation] != z.Credential {
		// Never reuse a previous credential while the operator fills the new one.
		// Guard against deletion of a replacement or a concurrent update.
		uid, version := s.GetUID(), s.GetResourceVersion()
		opts := metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &version}}
		if err := api.Delete(ctx, name, opts); err != nil && !apierrors.IsNotFound(err) {
			return failure("delete", err)
		}
		return "CredentialUnavailable", nil
	}
	encoded := field(s, "data", "provider")
	if encoded == "" {
		return "CredentialUnavailable", nil
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	defer clear(data)
	if err != nil {
		return "InvalidCredential", nil
	}
	return c.run(ctx, z, data), nil
}
