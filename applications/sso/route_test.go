package main

import (
	"testing"

	"github.com/theking90000/chomage/base"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestAdminExposure(t *testing.T) {
	r, api := fixture(t)
	e := exposure{r, "private"}
	ctx := t.Context()
	admins := api.Resource(accounts).Namespace(r.namespace)
	http := api.Resource(routes).Namespace(r.namespace)
	check := func(state base.State, open bool) {
		t.Helper()
		res, err := e.Reconcile(ctx)
		if err != nil || res.State != state {
			t.Fatalf("route: %+v %v", res, err)
		}
		obj, err := http.Get(ctx, routeName, meta.GetOptions{})
		if !open {
			if !apierrors.IsNotFound(err) {
				t.Fatalf("unexpected exposure: %v %v", obj, err)
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		s := spec(obj)
		parent := list(s, "parentRefs")[0].(fields)
		if meta.GetControllerOf(obj).UID != "admin-1" || list(s, "hostnames")[0] != "sso.example.com" || parent["name"] != "private" || parent["kind"] != "Edge" || parent["group"] != "edge.chomage.dev" {
			t.Fatal(obj)
		}
	}
	check(base.Blocked, false)
	admin := &object{Object: fields{
		"apiVersion": pocket.String(), "kind": "PocketIDUser",
		"metadata": fields{"name": adminName, "namespace": r.namespace, "uid": "admin-1", "generation": int64(2)},
		"spec":     fields{"admin": true, "username": fields{"value": r.username}, "email": fields{"value": r.email}},
	}}
	if _, err := admins.Create(ctx, admin, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	check(base.Blocked, false)
	condition := fields{"type": "Ready", "status": "True", "observedGeneration": int64(1)}
	status := fields{"userID": "123", "isAdmin": true, "conditions": []any{condition}}
	admin.Object["status"] = status
	save := func() {
		t.Helper()
		if _, err := admins.UpdateStatus(ctx, admin, meta.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	save()
	check(base.Blocked, false)
	condition["observedGeneration"] = int64(2)
	condition["status"] = "False"
	condition["reason"] = "LoginCodeError"
	save()
	check(base.Blocked, false)
	condition["status"] = "True"
	delete(condition, "reason")
	for field, value := range (fields{"isAdmin": false, "disabled": true, "userID": ""}) {
		old := status[field]
		status[field] = value
		save()
		check(base.Blocked, false)
		if old == nil {
			delete(status, field)
		} else {
			status[field] = old
		}
	}
	save()
	check(base.Pending, true)
	check(base.Converged, true)
	condition["status"] = "False"
	condition["reason"] = "LoginCodeError"
	save()
	check(base.Converged, true)
	admin.SetAnnotations(map[string]string{"pocketid.internal/generate-login-code": "true"})
	condition["reason"] = "RateLimited"
	save()
	check(base.Converged, true)
	status["isAdmin"] = false
	save()
	check(base.Pending, false)
	status["isAdmin"] = true
	condition["status"] = "True"
	save()
	check(base.Pending, true)
	condition["status"] = "False"
	condition["reason"] = "InstanceNotReady"
	save()
	check(base.Pending, false)
	condition["status"] = "True"
	save()
	check(base.Pending, true)
	e.edge = ""
	check(base.Pending, false)
	check(base.Converged, false)
}

func TestAdminConflict(t *testing.T) {
	r, api := fixture(t)
	user := &object{Object: fields{"apiVersion": sso.String(), "kind": "SSOUser", "metadata": fields{"name": "other", "namespace": r.namespace}, "spec": fields{"username": "other", "email": "OPS@example.com"}}}
	if _, err := api.Resource(users).Namespace(r.namespace).Create(t.Context(), user, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	runPass(t, r)
	if _, err := api.Resource(accounts).Namespace(r.namespace).Get(t.Context(), "other", meta.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatal("created conflicting user", err)
	}
	if fetch(t, r, users, r.namespace, "other").Object["status"].(fields)["reason"] != "AdminConflict" {
		t.Fatal("missing AdminConflict")
	}
}

func TestPreserveUnrelatedRoute(t *testing.T) {
	r, api := fixture(t)
	http := api.Resource(routes).Namespace(r.namespace)
	existing := &object{Object: fields{"apiVersion": routes.GroupVersion().String(), "kind": "HTTPRoute", "metadata": fields{"name": routeName, "namespace": r.namespace}}}
	if _, err := http.Create(t.Context(), existing, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	res, err := (exposure{r, "private"}).Reconcile(t.Context())
	if err != nil || res.State != base.Blocked {
		t.Fatalf("expected ownership conflict: %+v %v", res, err)
	}
	fetch(t, r, routes, r.namespace, routeName)
}
