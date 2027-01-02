package main

import (
	"reflect"
	"strings"
	"testing"

	"github.com/theking90000/chomage/base"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func checkGroupStatus(t *testing.T, r reconciler, name, reason string) {
	t.Helper()
	g := fetch(t, r, groups, r.namespace, name)
	status := g.Object["status"].(fields)
	conditions := list(status, "conditions")
	if status["observedGeneration"] != g.GetGeneration() || len(conditions) != 2 {
		t.Fatal(status)
	}
	ready, resolved := conditions[0].(fields), conditions[1].(fields)
	if status["reason"] != "Ready" || ready["type"] != "Ready" || ready["status"] != "True" {
		t.Fatal(status)
	}
	want := "False"
	if reason == "Resolved" {
		want = "True"
	}
	if resolved["type"] != "GrantsResolved" || resolved["reason"] != reason || resolved["status"] != want {
		t.Fatal(status)
	}
}

// An absent application should neither block convergence nor change another
// group's effective permissions. Test the public ConfigMap discovery path.
func TestIndependentGrants(t *testing.T) {
	r, api := fixture(t)
	ctx := t.Context()
	cm := fetch(t, r, configs, "apps", "reports")
	cm.Object["data"] = fields{"client.yaml": document + "\nidentifier: reporting"}
	if _, err := api.Resource(configs).Namespace("apps").Update(ctx, cm, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	for name, grants := range map[string][]any{
		"editors": {
			fields{"client": "reporting", "permissions": []any{"write", "unknown"}},
			fields{"client": "future", "permissions": []any{"read"}},
		},
		"viewers": {fields{"client": "reporting", "permissions": []any{"read"}}},
		"waiting": {fields{"client": "future", "permissions": []any{"read"}}},
		"empty":   {},
	} {
		group := &object{Object: fields{"apiVersion": sso.String(), "kind": "SSOGroup", "metadata": fields{"name": name, "namespace": r.namespace, "uid": name}, "spec": fields{"displayName": name, "grants": grants}}}
		if _, err := api.Resource(groups).Namespace(r.namespace).Create(ctx, group, meta.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	runPass(t, r)
	runPass(t, r)
	for _, name := range []string{"editors", "viewers", "waiting", "empty"} {
		ready(t, r, teams, r.namespace, name)
	}
	runPass(t, r)
	ready(t, r, policies, "apps", "reports")
	runPass(t, r)
	ready(t, r, applications, "apps", "reports")
	runPass(t, r)
	if runPass(t, r) != base.Converged {
		t.Fatal("unresolved grants blocked convergence")
	}
	checkGroupStatus(t, r, "editors", "MultipleIssues")
	checkGroupStatus(t, r, "viewers", "Resolved")
	checkGroupStatus(t, r, "waiting", "ClientNotFound")
	checkGroupStatus(t, r, "empty", "Resolved")
	status := fetch(t, r, groups, r.namespace, "editors").Object["status"].(fields)
	message := str(list(status, "conditions")[1].(fields), "message")
	if !strings.Contains(message, "reporting/unknown") || !strings.Contains(message, "future") {
		t.Fatal(message)
	}
	app := spec(fetch(t, r, applications, "apps", "reports"))
	if !reflect.DeepEqual(app["allowedUserGroups"], []any{fields{"namespace": r.namespace, "name": "editors"}, fields{"namespace": r.namespace, "name": "viewers"}}) {
		t.Fatal(app)
	}
	for name, want := range map[string]string{"editors": `["write"]`, "viewers": `["read"]`} {
		claims := list(spec(fetch(t, r, teams, r.namespace, name)), "customClaims")
		if len(claims) != 1 || claims[0].(fields)["value"] != want {
			t.Fatal(claims)
		}
	}
}

func TestLogicalGrantResolution(t *testing.T) {
	client := func(id string) *object {
		return &object{Object: fields{"spec": fields{"identifier": id, "permissions": []any{fields{"name": "read"}}}}}
	}
	g := &object{Object: fields{"spec": fields{"grants": []any{
		fields{"client": "reports", "permissions": []any{"read", "write"}},
		fields{"clientRef": fields{"namespace": "apps", "name": "pinned"}, "permissions": []any{"read"}},
	}}}}
	catalog := map[string]*object{"apps/pinned": client(""), "apps/reports": client("reports")}
	check := func(reason string, want map[string][]string) {
		t.Helper()
		got, condition := groupGrants(g, catalog, logicalClients(catalog))
		if !reflect.DeepEqual(got, want) || condition["reason"] != reason {
			t.Fatal(got, condition)
		}
	}
	check("UnknownPermission", map[string][]string{"apps/reports": {"read"}, "apps/pinned": {"read"}})
	catalog["new/instance"] = client("reports")
	check("AmbiguousClient", map[string][]string{"apps/pinned": {"read"}})
	delete(catalog, "apps/reports")
	spec(catalog["new/instance"])["permissions"] = []any{fields{"name": "write"}, fields{"name": "read"}}
	check("Resolved", map[string][]string{"new/instance": {"read", "write"}, "apps/pinned": {"read"}})
	delete(catalog, "new/instance")
	catalog["apps/reports"] = client("")
	check("ClientNotFound", map[string][]string{"apps/pinned": {"read"}})
}
