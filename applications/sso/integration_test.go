package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/theking90000/chomage/base"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
)

// integration.sh supplies a disposable local API and the pinned upstream binaries.
func TestPocketIDIntegration(t *testing.T) {
	dir := os.Getenv("SSO_INTEGRATION_DIR")
	if dir == "" {
		t.Skip("run integration.sh")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	cfg := &rest.Config{Host: "https://127.0.0.1:16443", TLSClientConfig: rest.TLSClientConfig{CAFile: dir + "/client.crt", CertFile: dir + "/client.crt", KeyFile: dir + "/client.key"}, Timeout: 5 * time.Second}
	connect := func(sa string) dynamic.Interface {
		c := rest.CopyConfig(cfg)
		if sa != "" {
			c.Impersonate.UserName = "system:serviceaccount:chomage-system:" + sa
		}
		api, err := dynamic.NewForConfig(c)
		if err != nil {
			t.Fatal(err)
		}
		return api
	}
	api := connect("")
	r := reconciler{connect("sso"), "chomage-system", "http://localhost:17411", "operator", "ops@example.com"}
	waitFor := func(label string, check func() bool) {
		t.Helper()
		for !check() {
			select {
			case <-ctx.Done():
				t.Fatal("timeout:", label)
			case <-time.After(time.Second):
			}
		}
	}
	admin := r
	admin.api = api
	waitFor("bootstrap", func() bool {
		return r.adminReady(fetch(t, admin, accounts, r.namespace, adminName), false) && readiness(fetch(t, admin, policies, r.namespace, denyName)) == "Ready"
	})
	user := fetch(t, admin, accounts, r.namespace, adminName)
	if err := os.WriteFile(dir+"/admin-id", []byte(str(user.Object["status"].(fields), "userID")), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/admin-uid", []byte(user.GetUID()), 0600); err != nil {
		t.Fatal(err)
	}
	if len(user.GetFinalizers()) == 0 {
		t.Fatal("upstream administrator finalizer missing")
	}
	grant := fields{"client": "reporting", "permissions": []any{"read"}}
	team := &object{Object: fields{"apiVersion": sso.String(), "kind": "SSOGroup", "metadata": fields{"name": "readers"}, "spec": fields{"displayName": "Readers", "grants": []any{grant}}}}
	for _, invalid := range []fields{
		{"permissions": []any{"read"}},
		{"client": "reporting", "clientRef": fields{"namespace": "apps", "name": "reports"}, "permissions": []any{"read"}},
		{"client": "Invalid ID", "permissions": []any{"read"}},
	} {
		bad := team.DeepCopy()
		spec(bad)["grants"] = []any{invalid}
		if _, err := api.Resource(groups).Namespace(r.namespace).Create(ctx, bad, meta.CreateOptions{DryRun: []string{meta.DryRunAll}}); !apierrors.IsInvalid(err) {
			t.Fatalf("unexpected grant admission: %v", err)
		}
	}
	if _, err := api.Resource(groups).Namespace(r.namespace).Create(ctx, team, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	converge := func() bool {
		res, err := r.Reconcile(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return res.State == base.Converged
	}
	waitFor("group before application", converge)
	checkGroupStatus(t, admin, "readers", "ClientNotFound")
	cm := &object{Object: fields{"apiVersion": "v1", "kind": "ConfigMap", "metadata": fields{"name": "reports", "labels": fields{"sso.chomage.dev/client": "true"}}, "data": fields{"client.yaml": document + "\nidentifier: reporting"}}}
	if _, err := api.Resource(configs).Namespace("apps").Create(ctx, cm, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	waitFor("initial reconciliation", converge)
	checkGroupStatus(t, admin, "readers", "Resolved")
	token, err := os.ReadFile(dir + "/api-key")
	if err != nil {
		t.Fatal(err)
	}
	// Read the actual server, never infer provider access from the requested spec.
	hasGroups := func(k string, n int) bool {
		req, err := http.NewRequestWithContext(ctx, "GET", "http://127.0.0.1:17411/api/admin/clients/"+identity(k), nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-API-Key", strings.TrimSpace(string(token)))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var client struct {
			IsGroupRestricted bool
			AllowedUserGroups []json.RawMessage
		}
		if res.StatusCode != 200 || json.NewDecoder(res.Body).Decode(&client) != nil {
			t.Fatal("read Pocket ID client", res.StatusCode)
		}
		return client.IsGroupRestricted && len(client.AllowedUserGroups) == n
	}
	if !hasGroups("apps/reports", 1) {
		t.Fatal("expected one authorized group")
	}
	// A second claimant suspends this logical grant. Neither client wins
	// by list order. Renaming it restores the original grant automatically.
	other := &object{Object: fields{"apiVersion": sso.String(), "kind": "OIDCClient", "metadata": fields{"name": "other"}, "spec": fields{
		"identifier": "reporting", "displayName": "Other", "secretName": "other-oidc", "redirectUris": []any{"https://other.example.com/callback"}, "permissions": []any{fields{"name": "read"}},
	}}}
	if _, err := api.Resource(clients).Namespace(r.namespace).Create(ctx, other, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	waitFor("ambiguous identifier", converge)
	checkGroupStatus(t, admin, "readers", "AmbiguousClient")
	if !hasGroups("apps/reports", 0) || !hasGroups(r.namespace+"/other", 0) {
		t.Fatal("ambiguous grant applied")
	}
	other = fetch(t, admin, clients, r.namespace, "other")
	spec(other)["identifier"] = "other"
	if _, err := api.Resource(clients).Namespace(r.namespace).Update(ctx, other, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	waitFor("identifier recovery", converge)
	checkGroupStatus(t, admin, "readers", "Resolved")
	if !hasGroups("apps/reports", 1) {
		t.Fatal("grant did not recover")
	}

	// Pocket ID rejects a mapping of the reserved sub claim. Leave the policy
	// broken until the separate restriction has reached the provider.
	policy := fetch(t, admin, policies, "apps", "reports")
	list(spec(policy), "claimMappings")[0].(fields)["claimName"] = "sub"
	if _, err := api.Resource(policies).Namespace("apps").Update(ctx, policy, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	waitFor("upstream policy rejection", func() bool { return readiness(fetch(t, admin, policies, "apps", "reports")) == "UpstreamNotReady" })
	p := pass{reconciler: r, ctx: ctx}
	p.restrict(fetch(t, r, clients, "apps", "reports"))
	if len(p.failures) > 0 {
		t.Fatal(p.failures)
	}
	waitFor("provider restriction", func() bool { return hasGroups("apps/reports", 0) })
	if readiness(fetch(t, admin, policies, "apps", "reports")) != "UpstreamNotReady" {
		t.Fatal("application policy recovered before withdrawal was verified")
	}
	waitFor("policy recovery", converge)
	if !hasGroups("apps/reports", 1) {
		t.Fatal("access did not recover")
	}
	if err := cleanup(ctx, connect("sso-cleanup"), r.namespace, "sso"); err != nil {
		t.Fatal(err)
	}
}
