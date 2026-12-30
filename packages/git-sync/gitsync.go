// Package gitsync delegates fetching and applying a Git repository to Flux.
package gitsync

import (
	"context"
	"embed"
	"encoding/base64"
	"fmt"
	"reflect"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/dynamic"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/controller"
	"github.com/theking90000/chomage/packages/credentials"
	"github.com/theking90000/chomage/packages/resources"
)

//go:embed crds/*.yaml
var definitions embed.FS

const namespace = "flux-system"

var (
	syncs          = schema.GroupVersionResource{Group: "git.chomage.dev", Version: "v1", Resource: "gitsyncs"}
	repositories   = schema.GroupVersionResource{Group: "source.toolkit.fluxcd.io", Version: "v1", Resource: "gitrepositories"}
	kustomizations = schema.GroupVersionResource{Group: "kustomize.toolkit.fluxcd.io", Version: "v1", Resource: "kustomizations"}
	secrets        = schema.GroupVersionResource{Version: "v1", Resource: "secrets"}
)

// New maintains the GitSync definition and its dependents on the same API.
func New() base.Reconciler {
	return compose.Sequential{Resources(), reconciler{}}
}

type reconciler struct{}

func (r reconciler) Reconcile(ctx context.Context) (base.Result, error) {
	api, err := resources.ClientFromContext(ctx)
	if err != nil {
		return base.Result{}, err
	}
	return r.reconcile(ctx, api)
}

func (r reconciler) reconcile(ctx context.Context, api dynamic.Interface) (base.Result, error) {
	list, err := api.Resource(syncs).List(ctx, metav1.ListOptions{})
	if err != nil {
		return failure(ctx, "list GitSync", err)
	}
	var group compose.Group
	for i := range list.Items {
		obj := &list.Items[i]
		if obj.GetDeletionTimestamp() != nil {
			continue
		}
		ref, _, _ := unstructured.NestedString(obj.Object, "spec", "credentials")
		group = append(group, declaration{api, obj, ref})
	}
	return group.Reconcile(ctx)
}

type declaration struct {
	api        dynamic.Interface
	obj        *unstructured.Unstructured
	credential string
}

func (d declaration) Reconcile(ctx context.Context) (base.Result, error) {
	name := d.obj.GetName()
	if d.obj.GetUID() == "" || d.obj.GetResourceVersion() == "" {
		return base.Result{State: base.Unknown, Message: "incomplete GitSync/" + name}, nil
	}
	spec, _, err := unstructured.NestedStringMap(d.obj.Object, "spec")
	interval, parseErr := time.ParseDuration(spec["interval"])
	if err != nil || parseErr != nil || interval <= 0 {
		return base.Result{State: base.Blocked, Message: "invalid GitSync/" + name + " spec"}, nil
	}
	// Include Flux CRD defaults so that an unchanged pass performs no writes.
	source := map[string]any{
		"url": spec["url"], "ref": map[string]any{"branch": spec["branch"]},
		"interval": spec["interval"], "timeout": "60s",
	}
	secret := "git-sync-" + string(d.obj.GetUID())
	if d.credential != "" {
		data, err := d.sshData(ctx)
		if err != nil {
			return base.Result{State: base.Blocked, Message: err.Error()}, ctx.Err()
		}
		result, err := d.ensure(ctx, secrets, "Secret", secret, data)
		if err != nil || result.State != base.Converged {
			return result, err
		}
		source["secretRef"] = map[string]any{"name": secret}
	}
	result, err := d.ensure(ctx, repositories, "GitRepository", name, source)
	if err != nil || result.State != base.Converged {
		return result, err
	}
	if d.credential == "" {
		// Withdraw the key only after observing the detached source.
		result, err = d.ensure(ctx, secrets, "Secret", secret, nil)
		if err != nil || result.State != base.Converged {
			return result, err
		}
	}
	// Flux owns readiness and retries, including when a manifest's CRD is
	// missing. A failed apply must not hold up the operator's next round.
	return d.ensure(ctx, kustomizations, "Kustomization", name, map[string]any{
		"sourceRef": map[string]any{"kind": "GitRepository", "name": name},
		"path":      "./", "interval": spec["interval"], "retryInterval": spec["interval"],
		// Removing a manifest withdraws it. Stopping sync leaves the installation intact.
		"prune": true, "deletionPolicy": "Orphan",
		"force": false, "wait": false,
	})
}

func (d declaration) sshData(ctx context.Context) (map[string]any, error) {
	raw, err := credentials.Resolve(ctx, credentials.Ref{Name: d.credential})
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	var fields map[string]string
	if yaml.UnmarshalStrict(raw, &fields) != nil || fields["identity"] == "" || fields["known_hosts"] == "" {
		return nil, fmt.Errorf("expected SSH identity and known_hosts in Credential/%s", d.credential)
	}
	data := make(map[string]any)
	for _, key := range []string{"identity", "known_hosts", "password"} {
		if value, ok := fields[key]; ok {
			data[key] = base64.StdEncoding.EncodeToString([]byte(value))
		}
	}
	return data, nil
}

func (d declaration) ensure(ctx context.Context, gvr schema.GroupVersionResource, kind, name string, value map[string]any) (base.Result, error) {
	resource := d.api.Resource(gvr).Namespace(namespace)
	target := kind + "/" + namespace + "/" + name
	field := "spec"
	if gvr == secrets {
		field = "data"
	}
	live, err := resource.Get(ctx, name, metav1.GetOptions{})
	missing := apierrors.IsNotFound(err) && !apierrors.IsUnexpectedServerError(err)
	switch {
	case missing && value == nil:
		return base.Result{State: base.Converged}, nil
	case missing:
		live = &unstructured.Unstructured{}
		live.SetGroupVersionKind(gvr.GroupVersion().WithKind(kind))
		live.SetName(name)
		live.SetNamespace(namespace)
		live.SetOwnerReferences([]metav1.OwnerReference{*metav1.NewControllerRef(d.obj, syncs.GroupVersion().WithKind("GitSync"))})
	case err != nil:
		return failure(ctx, "get "+target, err)
	case !metav1.IsControlledBy(live, d.obj) || live.GetDeletionTimestamp() != nil:
		return base.Result{State: base.Blocked, Message: target + " is unmanaged or terminating"}, nil
	case value != nil && reflect.DeepEqual(live.Object[field], value):
		return base.Result{State: base.Converged}, nil
	}
	if gvr == secrets && value != nil {
		fresh, err := d.sshData(ctx)
		if err != nil || !reflect.DeepEqual(fresh, value) {
			return base.Result{State: base.Unknown, Message: "Credential changed during reconciliation"}, ctx.Err()
		}
	}
	current, err := d.api.Resource(syncs).Get(ctx, d.obj.GetName(), metav1.GetOptions{})
	if err != nil {
		return failure(ctx, "get GitSync/"+d.obj.GetName(), err)
	}
	if current.GetUID() != d.obj.GetUID() || current.GetResourceVersion() != d.obj.GetResourceVersion() || current.GetDeletionTimestamp() != nil {
		return base.Result{State: base.Unknown, Message: "GitSync changed during reconciliation"}, nil
	}
	live.Object[field] = value
	switch {
	case missing:
		_, err = resource.Create(ctx, live, metav1.CreateOptions{})
	case value == nil:
		uid, version := live.GetUID(), live.GetResourceVersion()
		err = resource.Delete(ctx, name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &version}})
	default:
		_, err = resource.Update(ctx, live, metav1.UpdateOptions{})
	}
	if err != nil {
		return failure(ctx, "write "+target, err)
	}
	return base.Result{State: base.Pending}, nil
}

func failure(ctx context.Context, operation string, err error) (base.Result, error) {
	if ctx.Err() != nil {
		return base.Result{}, ctx.Err()
	}
	// The API can echo a rejected Secret. Preserve only the reason.
	msg := operation + ": " + string(apierrors.ReasonForError(err))
	if apierrors.IsNotFound(err) || apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) || apierrors.IsInvalid(err) {
		return base.Result{State: base.Blocked, Message: msg}, nil
	}
	return base.Result{}, fmt.Errorf("%s", msg)
}

// Watches observes declarations and drift in the managed specs. Flux owns readiness.
func Watches() []controller.Watch {
	return []controller.Watch{
		{Resource: syncs},
		{Resource: repositories, Namespace: namespace, GenerationOnly: true},
		{Resource: kustomizations, Namespace: namespace, GenerationOnly: true},
	}
}
