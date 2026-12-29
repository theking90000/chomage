package main

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic/fake"
	ktesting "k8s.io/client-go/testing"
)

// Simulate the operator writing or rotating the annotated key.
func fillProvider(t *testing.T, c reconciler, name, value string) {
	t.Helper()
	api := c.client.Resource(secrets).Namespace(c.namespace)
	s, err := api.Get(t.Context(), "dns-"+name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	s.Object["data"] = map[string]any{"provider": base64.StdEncoding.EncodeToString([]byte(value))}
	if _, err := api.Update(t.Context(), s, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
}

func TestDomainCredentials(t *testing.T) {
	ctx := t.Context()
	client := fake.NewSimpleDynamicClient(runtime.NewScheme())
	var used string
	c := reconciler{client: client, namespace: "system", run: func(_ context.Context, z zone, data []byte) string {
		used = z.Name + "/" + string(data)
		return "Ready"
	}}
	domain := func(name string) *u.Unstructured {
		return &u.Unstructured{Object: map[string]any{
			"apiVersion": "dns.chomage.dev/v1", "kind": "Domain",
			"metadata": map[string]any{"name": name, "uid": "uid-" + name},
		}}
	}
	get := func(d *u.Unstructured) *u.Unstructured {
		t.Helper()
		s, err := client.Resource(secrets).Namespace("system").Get(ctx, "dns-"+d.GetName(), metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	check := func(d *u.Unstructured, credential, want string) {
		t.Helper()
		used = ""
		reason, err := c.publish(ctx, d, zone{Name: d.GetName(), Credential: credential})
		if err != nil || used != want || (want == "" && reason != "CredentialUnavailable") || (want != "" && reason != "Ready") {
			t.Fatalf("unexpected provider call or status for %s: %s %v", d.GetName(), reason, err)
		}
	}
	a, b := domain("example.com"), domain("example.org")
	for _, d := range []*u.Unstructured{a, b} {
		check(d, "shared", "")
		s := get(d)
		if !metav1.IsControlledBy(s, d) || s.GetAnnotations()["credentials.chomage.dev/provider"] != "shared" || s.Object["data"] != nil {
			t.Fatal("expected an empty Secret owned by the Domain with one provider request")
		}
	}
	fillProvider(t, c, a.GetName(), "first")
	check(b, "shared", "")
	check(a, "shared", "example.com/first")
	fillProvider(t, c, b.GetName(), "second")
	fillProvider(t, c, a.GetName(), "rotated")
	client.ClearActions()
	check(a, "shared", "example.com/rotated")
	check(b, "shared", "example.org/second")
	if len(client.Actions()) != 2 {
		t.Fatal("expected only two reads")
	}
	client.ClearActions()
	check(a, "replacement", "")
	actions := client.Actions()
	if len(actions) != 2 || actions[1].GetVerb() != "delete" {
		t.Fatal("expected removal of the old Secret")
	}
	check(a, "replacement", "")
	s := get(a)
	if s.GetAnnotations()[providerAnnotation] != "replacement" || field(s, "data", "provider") != "" {
		t.Fatal("old data survived a change of Credential")
	}
	check(a, "replacement", "")
	check(b, "shared", "example.org/second")
	fillProvider(t, c, a.GetName(), "new")
	check(a, "replacement", "example.com/new")

	// Kubernetes GC may still be removing the prior Domain's Secret.
	a.SetUID("recreated")
	client.ClearActions()
	used = ""
	if _, err := c.publish(ctx, a, zone{Name: a.GetName(), Credential: "replacement"}); err == nil || used != "" || len(client.Actions()) != 1 {
		t.Fatal("adopted or used a Secret belonging to a different Domain UID")
	}
}

func TestProviderSecretFailure(t *testing.T) {
	client := fake.NewSimpleDynamicClient(runtime.NewScheme())
	client.PrependReactor("create", "secrets", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("sensitive API response")
	})
	c := reconciler{client: client, namespace: "system"}
	d := &u.Unstructured{Object: map[string]any{"metadata": map[string]any{"name": "example.com", "uid": "original"}}}
	reason, err := c.publish(t.Context(), d, zone{Name: d.GetName(), Credential: "test"})
	if reason != "CredentialUnavailable" || err == nil || !strings.Contains(err.Error(), "create Secret system/dns-example.com") || strings.Contains(err.Error(), "sensitive") {
		t.Fatal("expected a sanitized Secret creation error")
	}
}
