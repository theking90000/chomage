package controllers

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
)

var errAPI = errors.New("cannot verify Kubernetes response or controller installation request")

// Only these collections can ever receive a create request.
var collections = map[string]string{
	"Namespace":                "/api/v1/namespaces",
	"ResourceQuota":            "/api/v1/namespaces/flux-system/resourcequotas",
	"Service":                  "/api/v1/namespaces/flux-system/services",
	"ServiceAccount":           "/api/v1/namespaces/flux-system/serviceaccounts",
	"Deployment":               "/apis/apps/v1/namespaces/flux-system/deployments",
	"NetworkPolicy":            "/apis/networking.k8s.io/v1/namespaces/flux-system/networkpolicies",
	"CustomResourceDefinition": "/apis/apiextensions.k8s.io/v1/customresourcedefinitions",
	"ClusterRole":              "/apis/rbac.authorization.k8s.io/v1/clusterroles",
	"ClusterRoleBinding":       "/apis/rbac.authorization.k8s.io/v1/clusterrolebindings",
}

type cluster interface {
	state(context.Context) (reconcile.State, error)
	get(context.Context, string) (object, error)
	create(context.Context, object, bool) (object, error)
	grant(context.Context, string, []object, bool) (object, error)
}

type client struct {
	c      instance.Config
	access observe.Access
}

func (k client) state(ctx context.Context) (reconcile.State, error) {
	d, err := k.access.Live(ctx, k.c)
	if len(d.Issues) > 0 {
		return reconcile.State{}, errPlatform
	}
	return d.State, err
}

func (k client) get(ctx context.Context, path string) (object, error) {
	return k.raw(ctx, "GET", path, nil)
}

func (k client) create(ctx context.Context, doc object, preview bool) (object, error) {
	path, ok := collections[field(doc, "kind")]
	if !ok {
		return nil, errAPI
	}
	path += "?fieldManager=" + manager + "&fieldValidation=Strict"
	if preview {
		path += "&dryRun=All"
	}
	b, err := json.Marshal(doc)
	if err != nil {
		return nil, errAPI
	}
	return k.raw(ctx, "POST", path, b)
}

// Only the two pinned cluster-wide bindings can receive a JSON Patch.
func (k client) grant(ctx context.Context, key string, patch []object, preview bool) (object, error) {
	if key != helmCRB && key != adminCRB {
		return nil, errAPI
	}
	b, err := json.Marshal(patch)
	if err != nil {
		return nil, errAPI
	}
	path := collections["ClusterRoleBinding"] + "/" + key[len("ClusterRoleBinding/"):] + "?fieldManager=" + manager + "&fieldValidation=Strict"
	if preview {
		path += "&dryRun=All"
	}
	return k.raw(ctx, "PATCH", path, b)
}

func (k client) raw(ctx context.Context, method, path string, data []byte) (object, error) {
	if err := k.access.Recheck(k.c); err != nil {
		return nil, observe.ErrProfile
	}
	out, err := k.access.Kubernetes(ctx, method, path, data, 16<<20)
	if err != nil {
		return nil, err
	}
	var doc object
	if json.Unmarshal(out, &doc) != nil || len(doc) == 0 {
		return nil, errAPI
	}
	return doc, nil
}
