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

func TestDomainCredentials(t *testing.T) {
	ctx := t.Context()
	secret := testSecret()
	secret.SetAnnotations(map[string]string{"meta.helm.sh/release-name": "dns"})
	old, next := credentialKey("shared"), credentialKey("replacement")
	encode := func(value string) string { return base64.StdEncoding.EncodeToString([]byte(value)) }
	// An upgrade may leave data behind without its old Helm annotation.
	secret.Object["data"] = map[string]any{old: encode("stale"), "unrelated": encode("keep")}
	client := fake.NewSimpleDynamicClient(runtime.NewScheme(), secret)
	api := client.Resource(secrets).Namespace("system")
	var used string
	c := reconciler{client: client, namespace: "system", secret: "dns-providers", run: func(_ context.Context, _ zone, data []byte) string {
		used = string(data)
		return "Ready"
	}}
	domain := func(name string) u.Unstructured {
		return u.Unstructured{Object: map[string]any{"spec": map[string]any{"credentials": name}}}
	}
	project := func(refs ...u.Unstructured) *u.Unstructured {
		t.Helper()
		s, err := c.project(ctx, refs)
		if err != nil {
			t.Fatal(err)
		}
		if s.GetAnnotations()["meta.helm.sh/release-name"] != "dns" || field(s, "data", "unrelated") != encode("keep") {
			t.Fatal("changed unrelated Secret fields")
		}
		return s
	}
	fill := func(s *u.Unstructured, key, value string) {
		t.Helper()
		if err := u.SetNestedField(s.Object, encode(value), "data", key); err != nil {
			t.Fatal(err)
		}
		if _, err := api.Update(ctx, s, metav1.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	a, b := domain("shared"), domain("shared")
	s := project(a, b)
	if s.GetAnnotations()["credentials.chomage.dev/"+old] != "shared" || len(s.GetAnnotations()) != 2 || field(s, "data", old) != "" {
		t.Fatal("expected one fresh request")
	}
	z := zone{Credential: "shared"}
	if c.publish(ctx, z, s) != "CredentialUnavailable" || used != "" {
		t.Fatal("used stale data")
	}
	for _, value := range []string{"initial", "rotated"} {
		fill(s, old, value)
		client.ClearActions()
		s = project(a, b)
		if c.publish(ctx, z, s) != "Ready" || used != value || len(client.Actions()) != 1 {
			t.Fatal("expected a read-only pass with the latest operator value")
		}
	}
	b = domain("replacement")
	s = project(a, b)
	if field(s, "data", old) == "" || s.GetAnnotations()[credentialPrefix+next] != "replacement" {
		t.Fatal("lost a shared key or missed a new request")
	}
	used = ""
	if c.publish(ctx, zone{Credential: "replacement"}, s) != "CredentialUnavailable" || used != "" {
		t.Fatal("reused a different credential")
	}
	now := metav1.Now()
	a.SetDeletionTimestamp(&now)
	s = project(a, b)
	if field(s, "data", old) != "" || s.GetAnnotations()[credentialPrefix+old] != "" {
		t.Fatal("retained unused credential")
	}
	fill(s, next, "new")
	s = project()
	if len(s.GetAnnotations()) != 1 || field(s, "data", next) != "" {
		t.Fatal("last projection was not removed")
	}
}

func TestProjectionFailure(t *testing.T) {
	client := fake.NewSimpleDynamicClient(runtime.NewScheme(), testSecret())
	client.PrependReactor("patch", "secrets", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("sensitive API response")
	})
	c := reconciler{client: client, namespace: "system", secret: "dns-providers"}
	d := u.Unstructured{Object: map[string]any{"spec": map[string]any{"credentials": "example-dns"}}}
	s, err := c.project(t.Context(), []u.Unstructured{d})
	if s != nil || err == nil || !strings.Contains(err.Error(), "patch Secret system/dns-providers") || strings.Contains(err.Error(), "sensitive") {
		t.Fatal("expected a sanitized projection error")
	}
}
