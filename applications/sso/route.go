package main

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	"github.com/theking90000/chomage/base"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

const adminName = "bootstrap-admin"
const routeName = "pocket-id"

var routes = resource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}

// Only the upstream operator can attest that the account actually exists.
// The one-time link expires independently of the account.
func (r reconciler) adminReady(o *object, existing bool) bool {
	if o == nil || o.GetDeletionTimestamp() != nil || o.GetUID() == "" || o.GetGeneration() < 1 {
		return false
	}
	username, _, _ := u.NestedString(o.Object, "spec", "username", "value")
	email, _, _ := u.NestedString(o.Object, "spec", "email", "value")
	status, _ := o.Object["status"].(fields)
	if username != r.username || email != r.email || spec(o)["admin"] != true || spec(o)["disabled"] == true ||
		str(status, "userID") == "" || status["isAdmin"] != true || status["disabled"] == true {
		return false
	}
	if readiness(o) == "Ready" {
		return true
	}
	// A failed code renewal does not invalidate a previously verified account.
	if existing {
		for _, v := range list(status, "conditions") {
			c := v.(fields)
			renewing := o.GetAnnotations()["pocketid.internal/generate-login-code"] == "true"
			codeFailure := c["reason"] == "LoginCodeError" || (renewing && c["reason"] == "RateLimited")
			if codeFailure && c["type"] == "Ready" && c["observedGeneration"] == o.GetGeneration() && c["status"] == "False" {
				return true
			}
		}
	}
	return false
}

type exposure struct {
	reconciler
	edge string
}

func (e exposure) Reconcile(ctx context.Context) (base.Result, error) {
	api := e.api.Resource(routes).Namespace(e.namespace)
	route, err := api.Get(ctx, routeName, meta.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return base.Result{}, err
	}
	if err == nil {
		owner := meta.GetControllerOf(route)
		if owner == nil || owner.APIVersion != pocket.String() || owner.Kind != "PocketIDUser" || owner.Name != adminName {
			return base.Result{State: base.Blocked, Message: "HTTPRoute pocket-id belongs to another owner"}, nil
		}
		if route.GetDeletionTimestamp() != nil {
			return base.Result{State: base.Blocked, Message: "Waiting for HTTPRoute removal"}, nil
		}
	} else {
		route = nil
	}

	var admin *object
	if e.edge != "" {
		admin, err = e.api.Resource(accounts).Namespace(e.namespace).Get(ctx, adminName, meta.GetOptions{})
		// A failed observation cannot authorize a new route or withdraw a live one.
		if err != nil && !apierrors.IsNotFound(err) {
			return base.Result{}, fmt.Errorf("read administrator: %s", apierrors.ReasonForError(err))
		}
	}
	if e.edge == "" || !e.adminReady(admin, route != nil) || route != nil && !meta.IsControlledBy(route, admin) {
		if route != nil {
			uid, rv := route.GetUID(), route.GetResourceVersion()
			if err := api.Delete(ctx, routeName, meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &uid, ResourceVersion: &rv}}); err != nil {
				return base.Result{}, err
			}
			return base.Result{State: base.Pending}, nil
		}
		if e.edge == "" {
			return base.Result{State: base.Converged}, nil
		}
		return base.Result{State: base.Blocked, Message: "Waiting for PocketIDUser bootstrap-admin to be an active administrator"}, nil
	}

	desired := fields{
		"hostnames":  []any{strings.TrimPrefix(e.issuer, "https://")},
		"parentRefs": []any{fields{"group": "edge.chomage.dev", "kind": "Edge", "name": e.edge}},
		"rules": []any{fields{
			"matches":     []any{fields{"path": fields{"type": "PathPrefix", "value": "/"}}},
			"backendRefs": []any{fields{"group": "", "kind": "Service", "name": "pocket-id", "port": int64(1411), "weight": int64(1)}},
		}},
	}
	if route == nil {
		route = &object{Object: fields{"apiVersion": routes.GroupVersion().String(), "kind": "HTTPRoute", "spec": desired}}
		route.SetName(routeName)
		route.SetNamespace(e.namespace)
		owner := meta.NewControllerRef(admin, admin.GroupVersionKind())
		owner.BlockOwnerDeletion = nil
		route.SetOwnerReferences([]meta.OwnerReference{*owner})
		_, err = api.Create(ctx, route, meta.CreateOptions{})
	} else {
		annotations := route.GetAnnotations()
		if reflect.DeepEqual(spec(route), desired) && annotations["ingress.chomage.dev/https"] == "" && annotations["ingress.chomage.dev/dns"] == "" {
			return base.Result{State: base.Converged}, nil
		}
		delete(annotations, "ingress.chomage.dev/https")
		delete(annotations, "ingress.chomage.dev/dns")
		route.SetAnnotations(annotations)
		route.Object["spec"] = desired
		_, err = api.Update(ctx, route, meta.UpdateOptions{})
	}
	return base.Result{State: base.Pending}, err
}
