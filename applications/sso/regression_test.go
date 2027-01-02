package main

import (
	"reflect"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ktesting "k8s.io/client-go/testing"
)

func TestUnreadableAdminPreservesRouteState(t *testing.T) {
	r, api := fixture(t)
	e := exposure{r, "private"}
	api.PrependReactor("get", "pocketidusers", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewServiceUnavailable("temporary outage")
	})
	for _, exists := range []bool{false, true} {
		if exists {
			route := &object{Object: fields{"apiVersion": routes.GroupVersion().String(), "kind": "HTTPRoute", "metadata": fields{"name": routeName, "namespace": r.namespace}}}
			route.SetOwnerReferences([]meta.OwnerReference{{APIVersion: pocket.String(), Kind: "PocketIDUser", Name: adminName, UID: "admin-1", Controller: new(true)}})
			if _, err := api.Resource(routes).Namespace(r.namespace).Create(t.Context(), route, meta.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
		}
		api.ClearActions()
		if _, err := e.Reconcile(t.Context()); err == nil {
			t.Fatal("missing read error")
		}
		for _, a := range api.Actions() {
			if a.GetVerb() != "get" {
				t.Fatal("unexpected mutation", a)
			}
		}
	}
}

func TestDiscoveredClientRejection(t *testing.T) {
	for _, tc := range []struct {
		name, doc string
		failure   error
	}{
		{"second document", document + "\n---\n" + document, nil},
		{"malformed second document", document + "\n---\ninvalid: [", nil},
		{"empty second document", document + "\n---\n", nil},
		{"duplicate key", document + "\nsecretName: replaced", nil},
		{"invalid identifier", document + "\nidentifier: Invalid/Name", nil},
		{"empty identifier", document + "\nidentifier: \"\"", nil},
		{"unknown field", document + "\nunknown: true", nil},
		{"nested unknown", strings.Replace(document, "name: read", "name: read, unknown: true", 1), nil},
		{"wrong type", strings.Replace(document, "name: read", "name: read, description: [bad]", 1), nil},
		{"admission", document + "2", apierrors.NewInvalid(schema.GroupKind{Group: sso.Group, Kind: "OIDCClient"}, "reports", nil)},
		{"temporary", document + "2", apierrors.NewServiceUnavailable("retry")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, api := fixture(t)
			runPass(t, r)
			cm := fetch(t, r, configs, "apps", "reports")
			cm.Object["data"] = fields{"client.yaml": tc.doc}
			if _, err := api.Resource(configs).Namespace("apps").Update(t.Context(), cm, meta.UpdateOptions{}); err != nil {
				t.Fatal(err)
			}
			api.PrependReactor("update", "oidcclients", func(a ktesting.Action) (bool, runtime.Object, error) {
				if a.GetSubresource() != "" {
					return false, nil, nil
				}
				if tc.failure == nil {
					t.Fatal("invalid document reached Kubernetes")
				}
				return true, nil, tc.failure
			})
			_, err := r.Reconcile(t.Context())
			o, readErr := api.Resource(clients).Namespace("apps").Get(t.Context(), "reports", meta.GetOptions{})
			if apierrors.IsServiceUnavailable(tc.failure) {
				if err == nil || readErr != nil || spec(o)["secretName"] != "reports-oidc" {
					t.Fatalf("expected preserved client and error: %v, %v", err, readErr)
				}
			} else if err != nil || !apierrors.IsNotFound(readErr) {
				t.Fatalf("invalid client not withdrawn: %v, %v", err, readErr)
			}
		})
	}
}

func TestRevocationDespiteStaleMembership(t *testing.T) {
	r, api := fixture(t)
	ctx := t.Context()
	runPass(t, r)
	for name, permission := range map[string]string{"viewers": "read", "editors": "write"} {
		grant := fields{"clientRef": fields{"namespace": "apps", "name": "reports"}, "permissions": []any{permission}}
		group := &object{Object: fields{"apiVersion": sso.String(), "kind": "SSOGroup", "metadata": fields{"namespace": "system", "name": name, "uid": name}, "spec": fields{"displayName": name, "grants": []any{grant}}}}
		if _, err := api.Resource(groups).Namespace(r.namespace).Create(ctx, group, meta.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	runPass(t, r)
	for _, name := range []string{"viewers", "editors"} {
		ready(t, r, teams, "system", name)
	}
	runPass(t, r)
	ready(t, r, policies, "apps", "reports")
	runPass(t, r)
	claim := func(name string) fields {
		return list(spec(fetch(t, r, teams, "system", name)), "customClaims")[0].(fields)
	}
	stale := claim("editors")
	if stale["key"] != claim("viewers")["key"] {
		t.Fatal("memberships did not share the original claim")
	}
	// Pocket ID keeps the old write claim when an unknown member prevents the update.
	group := fetch(t, r, groups, "system", "editors")
	spec(group)["grants"] = []any{}
	spec(group)["members"] = []any{fields{"username": "missing"}}
	if _, err := api.Resource(groups).Namespace("system").Update(ctx, group, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	runPass(t, r)
	allowed := func() any { return spec(fetch(t, r, applications, "apps", "reports"))["allowedUserGroups"] }
	if !reflect.DeepEqual(allowed(), []any{}) {
		t.Fatal("open during transition")
	}
	// The fake API does not increment generation after a spec change.
	viewers := fetch(t, r, teams, "system", "viewers")
	viewers.SetGeneration(viewers.GetGeneration() + 1)
	if _, err := api.Resource(teams).Namespace("system").Update(ctx, viewers, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	// Preserve the provider's previous claim while its member lookup fails.
	failed := fetch(t, r, teams, "system", "editors")
	failed.Object["status"] = fields{
		"customClaims": []any{stale},
		"conditions":   []any{fields{"type": "Ready", "status": "False", "observedGeneration": failed.GetGeneration()}},
	}
	if _, err := api.Resource(teams).Namespace("system").UpdateStatus(ctx, failed, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	ready(t, r, policies, "apps", "reports")
	runPass(t, r)
	ready(t, r, applications, "apps", "reports")
	runPass(t, r)
	status := fetch(t, r, clients, "apps", "reports").Object["status"].(fields)
	if status["reason"] != "WaitingForGroups" || !reflect.DeepEqual(allowed(), []any{}) {
		t.Fatal("unconfirmed grants", status, allowed())
	}
	ready(t, r, teams, "system", "viewers")
	runPass(t, r)
	ready(t, r, policies, "apps", "reports")
	runPass(t, r)
	if !reflect.DeepEqual(allowed(), []any{fields{"name": "viewers", "namespace": "system"}}) {
		t.Fatal(allowed())
	}
	mappings := list(spec(fetch(t, r, policies, "apps", "reports")), "claimMappings")
	source := mappings[len(mappings)-1].(fields)["sourceValue"]
	if source == stale["key"] || source != claim("viewers")["key"] || claim("viewers")["value"] != `["read"]` {
		t.Fatal("old group can still supply write", source, stale)
	}
}

func TestRestrictionDetachesFailedPolicy(t *testing.T) {
	r, api := fixture(t)
	runPass(t, r)
	runPass(t, r)
	ready(t, r, policies, "apps", "reports")
	runPass(t, r)
	client := fetch(t, r, applications, "apps", "reports")
	spec(client)["allowedUserGroups"] = []any{fields{"name": "old"}}
	if _, err := api.Resource(applications).Namespace("apps").Update(t.Context(), client, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	policy := fetch(t, r, policies, "apps", "reports")
	list(policy.Object["status"].(fields), "conditions")[0].(fields)["status"] = "False"
	if _, err := api.Resource(policies).Namespace("apps").UpdateStatus(t.Context(), policy, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	runPass(t, r)
	locked := spec(fetch(t, r, applications, "apps", "reports"))
	if !reflect.DeepEqual(locked["allowedUserGroups"], []any{}) || !reflect.DeepEqual(locked["claimMappingPolicyRef"], fields{"name": denyName, "namespace": r.namespace}) {
		t.Fatal(locked)
	}
	ready(t, r, policies, "apps", "reports")
	runPass(t, r)
	if !reflect.DeepEqual(spec(fetch(t, r, applications, "apps", "reports"))["claimMappingPolicyRef"], fields{"name": "reports"}) {
		t.Fatal("did not restore client policy")
	}
}

func TestCleanupProtectsAccounts(t *testing.T) {
	r, api := fixture(t)
	ctx := t.Context()
	admins := api.Resource(accounts).Namespace(r.namespace)
	o := &object{Object: fields{"apiVersion": pocket.String(), "kind": "PocketIDUser", "metadata": fields{"name": adminName, "namespace": r.namespace}}}
	if _, err := admins.Create(ctx, o, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := cleanup(ctx, api, r.namespace, "sso"); err == nil {
		t.Fatal("accepted foreign resource")
	}
	o.SetAnnotations(map[string]string{"meta.helm.sh/release-name": "sso", "meta.helm.sh/release-namespace": r.namespace, "pocketid.internal/delete-from-pocket-id": "true"})
	if _, err := admins.Update(ctx, o, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := cleanup(ctx, api, r.namespace, "sso"); err == nil {
		t.Fatal("accepted provider deletion")
	}
	fetch(t, r, accounts, r.namespace, adminName)
}
