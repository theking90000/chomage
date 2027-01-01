package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"reflect"
	"testing"

	"github.com/theking90000/chomage/base"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic/fake"
)

const document = `version: v1
displayName: Reports
redirectUris: ["https://reports.example.com/callback"]
permissions: [{name: read}, {name: write}]
secretName: reports-oidc`

func fixture(t *testing.T) (reconciler, *fake.FakeDynamicClient) {
	t.Helper()
	api := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[resource]string{configs: "ConfigMapList", clients: "OIDCClientList", groups: "SSOGroupList", users: "SSOUserList"})
	cm := &object{Object: fields{"apiVersion": "v1", "kind": "ConfigMap", "metadata": fields{"name": "reports", "namespace": "apps", "uid": "source", "labels": fields{"sso.chomage.dev/client": "true"}}, "data": fields{"client.yaml": document}}}
	_, err := api.Resource(configs).Namespace("apps").Create(t.Context(), cm, meta.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return reconciler{api: api, namespace: "system", issuer: "https://sso.example.com", username: "operator", email: "ops@example.com"}, api
}

func runPass(t *testing.T, r reconciler) base.State {
	t.Helper()
	res, err := r.Reconcile(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return res.State
}

func fetch(t *testing.T, r reconciler, res resource, ns, name string) *object {
	t.Helper()
	o, err := r.api.Resource(res).Namespace(ns).Get(t.Context(), name, meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func ready(t *testing.T, r reconciler, res resource, ns, name string) {
	t.Helper()
	o := fetch(t, r, res, ns, name)
	o.Object["status"] = fields{"conditions": []any{fields{"type": "Ready", "status": "True", "reason": "Reconciled", "message": "ready", "lastTransitionTime": "2026-01-01T00:00:00Z", "observedGeneration": o.GetGeneration()}}}
	if _, err := r.api.Resource(res).Namespace(ns).UpdateStatus(t.Context(), o, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoveryAndGrants(t *testing.T) {
	r, api := fixture(t)
	ctx := t.Context()
	grant := fields{"clientRef": fields{"namespace": "apps", "name": "reports"}, "permissions": []any{"write", "read", "write"}}
	g := &object{Object: fields{"apiVersion": sso.String(), "kind": "SSOGroup", "metadata": fields{"name": "team", "namespace": "system", "uid": "group"}, "spec": fields{"displayName": "Team", "grants": []any{grant}}}}
	if _, err := api.Resource(groups).Namespace("system").Create(ctx, g, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	runPass(t, r)
	c := fetch(t, r, clients, "apps", "reports")
	if meta.GetControllerOf(c).UID != "source" {
		t.Fatal("lost ConfigMap ownership")
	}
	c.SetUID("client")
	if _, err := api.Resource(clients).Namespace("apps").Update(ctx, c, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	runPass(t, r)
	team := spec(fetch(t, r, teams, "system", "team"))
	if _, ok := team["users"]; ok {
		t.Fatal("manual membership overwritten")
	}
	claim := list(team, "customClaims")[0].(fields)
	if claim["value"] != `["read","write"]` {
		t.Fatal(claim)
	}
	ready(t, r, policies, "apps", "reports")
	runPass(t, r)
	app := func() fields { return spec(fetch(t, r, applications, "apps", "reports")) }
	if !reflect.DeepEqual(app()["allowedUserGroups"], []any{}) {
		t.Fatal("pending group opened access")
	}
	ready(t, r, teams, "system", "team")
	runPass(t, r)
	policy := spec(fetch(t, r, policies, "apps", "reports"))
	mappings := list(policy, "claimMappings")
	if policy["inheritBuiltIn"] != false || mappings[len(mappings)-1].(fields)["sourceValue"] != claim["key"] || claim["key"] == identity("other/reports") {
		t.Fatal(policy)
	}
	if !reflect.DeepEqual(app()["allowedUserGroups"], []any{}) {
		t.Fatal("unconfirmed policy opened access")
	}
	ready(t, r, policies, "apps", "reports")
	runPass(t, r)
	if !reflect.DeepEqual(app()["allowedUserGroups"], []any{fields{"name": "team", "namespace": "system"}}) {
		t.Fatal(app())
	}
	ready(t, r, applications, "apps", "reports")
	runPass(t, r)
	api.ClearActions()
	if runPass(t, r) != base.Converged {
		t.Fatal("not converged")
	}
	for _, a := range api.Actions() {
		if a.GetVerb() != "list" && a.GetVerb() != "get" {
			t.Fatal("unexpected write", a)
		}
	}
	grant["permissions"] = []any{"unknown"}
	spec(g)["members"] = []any{}
	if _, err := api.Resource(groups).Namespace("system").Update(ctx, g, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	runPass(t, r)
	team = spec(fetch(t, r, teams, "system", "team"))
	if !reflect.DeepEqual(team["users"], fields{"usernames": []any{}}) || len(list(team, "customClaims")) != 0 || !reflect.DeepEqual(app()["allowedUserGroups"], []any{}) {
		t.Fatal(team, app())
	}
	cm := fetch(t, r, configs, "apps", "reports")
	cm.SetLabels(nil)
	if _, err := api.Resource(configs).Namespace("apps").Update(ctx, cm, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	runPass(t, r)
	if _, err := api.Resource(clients).Namespace("apps").Get(ctx, "reports", meta.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatal("request not withdrawn", err)
	}
}

func TestDirectClientConflictAndUser(t *testing.T) {
	r, api := fixture(t)
	runPass(t, r)
	c := fetch(t, r, clients, "apps", "reports")
	c.SetOwnerReferences(nil)
	spec(c)["displayName"] = "Direct"
	if _, err := api.Resource(clients).Namespace("apps").Update(t.Context(), c, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	user := &object{Object: fields{"apiVersion": sso.String(), "kind": "SSOUser", "metadata": fields{"name": "alice", "namespace": "system", "uid": "user"}, "spec": fields{"username": "alice", "email": "alice@example.com"}}}
	if _, err := api.Resource(users).Namespace("system").Create(t.Context(), user, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	runPass(t, r)
	if spec(fetch(t, r, clients, "apps", "reports"))["displayName"] != "Direct" {
		t.Fatal("direct client overwritten")
	}
	account := spec(fetch(t, r, accounts, "system", "alice"))
	if account["admin"] != false || account["username"].(fields)["value"] != "alice" {
		t.Fatal(account)
	}
	for _, uri := range []string{"http://bad", "https://*.example.com", "https://user@example.com", "https://bad/#fragment"} {
		spec(c)["redirectUris"] = []any{uri}
		if validClient(spec(c)) {
			t.Fatal(uri)
		}
	}
}

func TestUpstreamPins(t *testing.T) {
	for file, digest := range map[string]string{
		"crds/pocket-id-v1.4.0.yaml":    "e435e205ace24828cfd3811b849cc752e14fcf70d426ad2ed4682530a71800b3",
		"upstream/operator-v1.4.0.yaml": "5f3f886e31af73e24e892be7ec49c7e12ceb983a5aba1a1a8cd57bc4d487ea12",
	} {
		b, err := os.ReadFile("chart/" + file)
		if err != nil || fmt.Sprintf("%x", sha256.Sum256(b)) != digest {
			t.Fatal(file, err)
		}
	}
}
