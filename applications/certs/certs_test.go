package main

import (
	"errors"
	"testing"

	wh "github.com/cert-manager/cert-manager/pkg/acme/webhook/apis/acme/v1alpha1"
	"github.com/theking90000/chomage/applications/certs/request"
	"github.com/theking90000/chomage/base"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestZone(t *testing.T) {
	zones := map[string]bool{"example.com": true, "apps.example.com": true}
	for _, tc := range []struct {
		hosts        []string
		zone, reason string
	}{
		{[]string{"example.com", "*.example.com"}, "example.com", ""},
		{[]string{"api.apps.example.com"}, "apps.example.com", ""},
		{[]string{"apps.example.com", "example.com"}, "", "MultipleZones"},
		{[]string{"badexample.com"}, "", "DomainUnavailable"},
		{[]string{"x.*.example.com"}, "", "InvalidCertificate"},
		{[]string{"example.com", "example.com"}, "", "InvalidCertificate"},
	} {
		if zone, reason := request.Zone("tls", tc.hosts, zones); zone != tc.zone || reason != tc.reason {
			t.Errorf("%v: %s %s", tc.hosts, zone, reason)
		}
	}
}

func TestSolver(t *testing.T) {
	client := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{bindings: "DNSBindingList"})
	api := client.Resource(bindings)
	s := solver{api}
	req := &wh.ChallengeRequest{ResolvedFQDN: "_acme-challenge.Example.com.", Key: "first"}
	if s.Present(req) == nil || len(client.Actions()) != 0 {
		t.Fatal("accepted request without ambient credential permission")
	}
	req.AllowAmbientCredentials = true
	req.ResourceNamespace = "cert-manager"
	for _, key := range []string{"first", "second"} {
		req.Key = key
		if s.Present(req) == nil {
			t.Fatal("acknowledged an unpublished record")
		}
		pending, err := api.List(t.Context(), metav1.ListOptions{})
		if err != nil {
			t.Fatal(err)
		}
		for i := range pending.Items {
			b := &pending.Items[i]
			if b.GetAnnotations()["dns.chomage.dev/cleanup"] != "true" {
				t.Fatal("missing cleanup request")
			}
			b.Object["status"] = map[string]any{"reason": "Published", "observedGeneration": b.GetGeneration()}
			if _, err := api.UpdateStatus(t.Context(), b, metav1.UpdateOptions{}); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.Present(req); err != nil {
			t.Fatal(err)
		}
	}
	req.UID = "different"
	for range 2 {
		if err := s.CleanUp(req); err != nil {
			t.Fatal(err)
		}
	}
	list, err := api.List(t.Context(), metav1.ListOptions{})
	if err != nil || len(list.Items) != 1 {
		t.Fatal(list, err)
	}
	first := &list.Items[0]
	if field(first, "spec", "name") != "_acme-challenge.example.com" || field(first, "spec", "record", "value") != "first" || field(first, "spec", "record", "type") != "TXT" {
		t.Fatal(first)
	}
	first.SetLabels(nil)
	if _, err := api.Update(t.Context(), first, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	req.Key = "first"
	if s.CleanUp(req) == nil || s.Present(req) == nil {
		t.Fatal("accepted foreign binding")
	}
}

func field(obj *u.Unstructured, path ...string) string {
	v, _, _ := u.NestedString(obj.Object, path...)
	return v
}

func fixture() (*fake.FakeDynamicClient, *u.Unstructured) {
	domain := &u.Unstructured{Object: map[string]any{"apiVersion": "dns.chomage.dev/v1", "kind": "Domain", "metadata": map[string]any{"name": "example.com"}}}
	c := &u.Unstructured{Object: map[string]any{"apiVersion": "certs.chomage.dev/v1", "kind": "Certificate", "metadata": map[string]any{"name": "site", "namespace": "prod", "uid": "original", "generation": int64(1)}, "spec": map[string]any{"secretName": "site-tls", "dnsNames": []any{"example.com", "*.example.com"}}}}
	return fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		managed: "CertificateList", certificates: "CertificateList", domains: "DomainList",
	}, c, domain), c
}

func TestReconcile(t *testing.T) {
	client, _ := fixture()
	ctx := t.Context()
	api := client.Resource(managed).Namespace("prod")
	pass := func(reason string) base.State {
		t.Helper()
		result, err := (reconciler{client}).Reconcile(ctx)
		if err != nil {
			t.Fatal(err)
		}
		c, err := client.Resource(certificates).Namespace("prod").Get(ctx, "site", metav1.GetOptions{})
		if err != nil || field(c, "status", "reason") != reason {
			t.Fatal(c, err)
		}
		return result.State
	}
	pass("Requested")
	child, err := api.Get(ctx, "site", metav1.GetOptions{})
	if err != nil || field(child, "spec", "issuerRef", "name") != "chomage-certs" || field(child, "spec", "secretName") != "site-tls" || metav1.GetControllerOf(child).UID != "original" {
		t.Fatal(child, err)
	}
	child.SetGeneration(2)
	ready := map[string]any{"type": "Ready", "status": "True", "observedGeneration": int64(1)}
	const expiry = "2030-01-02T03:04:05Z"
	child.Object["status"] = map[string]any{"conditions": []any{ready}, "notAfter": expiry}
	checkExpiry := func(want string) {
		t.Helper()
		c, err := client.Resource(certificates).Namespace("prod").Get(ctx, "site", metav1.GetOptions{})
		if err != nil || field(c, "status", "notAfter") != want {
			t.Fatalf("want expiry %q, got %v, %v", want, c, err)
		}
	}
	update := func() {
		if _, err := api.Update(ctx, child, metav1.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	update()
	pass("Issuing")
	checkExpiry("")
	ready["observedGeneration"] = int64(2)
	update()
	pass("Ready")
	checkExpiry(expiry)
	client.ClearActions()
	if pass("Ready") != base.Converged {
		t.Fatal("not converged")
	}
	for _, a := range client.Actions() {
		if a.GetVerb() != "list" && a.GetVerb() != "get" {
			t.Fatal(a)
		}
	}
	if err := u.SetNestedField(child.Object, "drift", "spec", "secretName"); err != nil {
		t.Fatal(err)
	}
	update()
	pass("Requested")
	repaired, err := api.Get(ctx, "site", metav1.GetOptions{})
	if err != nil || field(repaired, "spec", "secretName") != "site-tls" {
		t.Fatal(repaired, err)
	}
	if err := u.SetNestedField(repaired.Object, "Disabled", "spec", "renewal", "policy"); err != nil {
		t.Fatal(err)
	}
	child = repaired
	update()
	pass("Requested")
	child, err = api.Get(ctx, "site", metav1.GetOptions{})
	if err != nil || field(child, "spec", "renewal", "policy") == "Disabled" {
		t.Fatal(child, err)
	}
	pass("Ready")
	child.SetOwnerReferences(nil)
	update()
	pass("NameConflict")
}

func TestFailureAndRecovery(t *testing.T) {
	client, _ := fixture()
	r := reconciler{client}
	deny := true
	client.PrependReactor("create", "certificates", func(a ktesting.Action) (bool, runtime.Object, error) {
		if deny {
			return true, nil, apierrors.NewForbidden(managed.GroupResource(), "site", errors.New("denied"))
		}
		return false, nil, nil
	})
	if _, err := r.Reconcile(t.Context()); !apierrors.IsForbidden(err) {
		t.Fatal(err)
	}
	deny = false
	if _, err := r.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestMultipleZonesBlockCreation(t *testing.T) {
	client, c := fixture()
	ctx := t.Context()
	nested := &u.Unstructured{Object: map[string]any{"apiVersion": "dns.chomage.dev/v1", "kind": "Domain", "metadata": map[string]any{"name": "apps.example.com"}}}
	if _, err := client.Resource(domains).Create(ctx, nested, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	api := client.Resource(certificates).Namespace("prod")
	if err := u.SetNestedStringSlice(c.Object, []string{"example.com", "*.apps.example.com"}, "spec", "dnsNames"); err != nil {
		t.Fatal(err)
	}
	if _, err := api.Update(ctx, c, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := (reconciler{client}).Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := api.Get(ctx, "site", metav1.GetOptions{})
	if err != nil || field(got, "status", "reason") != "MultipleZones" {
		t.Fatal(got, err)
	}
	if _, err := client.Resource(managed).Namespace("prod").Get(ctx, "site", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatal(err)
	}
}

func TestSecretConflict(t *testing.T) {
	for _, resource := range []schema.GroupVersionResource{certificates, managed} {
		t.Run(resource.Group, func(t *testing.T) {
			client, c := fixture()
			ctx := t.Context()
			r := reconciler{client}
			other := c.DeepCopy()
			other.SetName("other")
			other.SetUID("other")
			other.SetAPIVersion(resource.GroupVersion().String())
			api := client.Resource(resource).Namespace("prod")
			if _, err := api.Create(ctx, other, metav1.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
			if _, err := r.Reconcile(ctx); err != nil {
				t.Fatal(err)
			}
			requests, err := client.Resource(certificates).List(ctx, metav1.ListOptions{})
			if err != nil {
				t.Fatal(err)
			}
			for i := range requests.Items {
				if field(&requests.Items[i], "status", "reason") != "SecretConflict" {
					t.Fatal(requests.Items[i])
				}
			}
			if _, err := client.Resource(managed).Namespace("prod").Get(ctx, "site", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
				t.Fatal("unexpected child", err)
			}
			if err := api.Delete(ctx, "other", metav1.DeleteOptions{}); err != nil {
				t.Fatal(err)
			}
			other.SetNamespace("dev")
			if _, err := client.Resource(resource).Namespace("dev").Create(ctx, other, metav1.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
			if _, err := r.Reconcile(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err := client.Resource(managed).Namespace("prod").Get(ctx, "site", metav1.GetOptions{}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestMissingDNSAPIWithdrawsReadiness(t *testing.T) {
	client, c := fixture()
	ctx := t.Context()
	api := client.Resource(certificates).Namespace("prod")
	c.Object["status"] = map[string]any{"reason": "Ready", "notAfter": "2030-01-02T03:04:05Z"}
	if _, err := api.UpdateStatus(ctx, c, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	client.PrependReactor("list", "domains", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewNotFound(domains.GroupResource(), "")
	})
	if _, err := (reconciler{client}).Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := api.Get(ctx, "site", metav1.GetOptions{})
	if err != nil || field(got, "status", "reason") != "DomainUnavailable" || field(got, "status", "notAfter") != "" {
		t.Fatal(got, err)
	}
}
