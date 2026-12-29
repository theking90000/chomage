package main

import (
	"context"
	"reflect"
	"regexp"
	"strings"

	"github.com/theking90000/chomage/applications/auto-updater/policy"
	"github.com/theking90000/chomage/base"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

var digestPattern = regexp.MustCompile("^sha256:[0-9a-f]{64}$")

const manager = "updater.chomage.dev/instance"

func fluxSpecs(repo *u.Unstructured, name, image string, p policy.Policy) (map[string]any, map[string]any) {
	source := map[string]any{"image": image, "interval": p.Interval, "provider": "generic", "exclusionList": []any{`^.*\.sig$`}}
	secret := field(repo, "spec", "secretRef", "name")
	if field(repo, "spec", "credentialRef", "name") != "" {
		secret = "oci-" + string(repo.GetUID())
	}
	if secret != "" {
		source["secretRef"] = map[string]any{"name": secret}
	}
	spec := map[string]any{"imageRepositoryRef": map[string]any{"name": name}, "digestReflectionPolicy": "Always", "interval": p.Interval}
	if p.Tag != "" {
		if strings.HasSuffix(p.Tag, ".sig") {
			// Flux restores the .sig exclusion for an empty list. No valid tag is empty.
			source["exclusionList"] = []any{"^$"}
		}
		spec["filterTags"] = map[string]any{"pattern": "^" + regexp.QuoteMeta(p.Tag) + "$"}
		spec["policy"] = map[string]any{"alphabetical": map[string]any{"order": "asc"}}
	} else {
		spec["policy"] = map[string]any{"semver": map[string]any{"range": p.Semver}}
	}
	return source, spec
}

func (a updater) owns(obj, pkg *u.Unstructured) bool {
	owner := metav1.GetControllerOf(obj)
	return owner != nil && owner.UID == pkg.GetUID() && owner.Name == pkg.GetName() && owner.Kind == "Package" && owner.APIVersion == version && obj.GetLabels()[manager] == a.name
}

func (a updater) ensure(ctx context.Context, pkg *u.Unstructured, name string, gvr schema.GroupVersionResource, kind string, spec map[string]any) (*u.Unstructured, base.Result, error) {
	api := a.client.Resource(gvr).Namespace(a.namespace)
	obj, err := api.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		obj = &u.Unstructured{Object: map[string]any{"apiVersion": gvr.GroupVersion().String(), "kind": kind, "spec": spec}}
		obj.SetName(name)
		obj.SetNamespace(a.namespace)
		obj.SetLabels(map[string]string{manager: a.name})
		controller := true
		obj.SetOwnerReferences([]metav1.OwnerReference{{APIVersion: version, Kind: "Package", Name: pkg.GetName(), UID: pkg.GetUID(), Controller: &controller}})
		_, err = api.Create(ctx, obj, metav1.CreateOptions{})
		return nil, base.Result{State: base.Pending}, err
	}
	if err != nil {
		return nil, base.Result{}, err
	}
	if !a.owns(obj, pkg) {
		return nil, base.Result{State: base.Blocked, Message: "foreign " + kind + "/" + name}, nil
	}
	wait := base.Result{State: base.Unknown, Message: "waiting for " + kind + "/" + name}
	if obj.GetDeletionTimestamp() != nil {
		return nil, wait, nil
	}
	if !reflect.DeepEqual(obj.Object["spec"], spec) {
		obj.Object["spec"] = spec
		_, err = api.Update(ctx, obj, metav1.UpdateOptions{})
		return nil, base.Result{State: base.Pending}, err
	}
	conditions, _, _ := u.NestedSlice(obj.Object, "status", "conditions")
	for _, entry := range conditions {
		c, _ := entry.(map[string]any)
		if c["type"] == "Ready" && c["status"] == "True" && c["observedGeneration"] == obj.GetGeneration() {
			return obj, base.Result{State: base.Converged}, nil
		}
	}
	return nil, wait, nil
}

// Kubernetes garbage collection covers Package deletion. An opt-out keeps the Package.
func (a updater) withdraw(ctx context.Context, pkg *u.Unstructured, name string) (base.Result, error) {
	state := base.Converged
	for _, gvr := range []schema.GroupVersionResource{policies, images} {
		api := a.client.Resource(gvr).Namespace(a.namespace)
		obj, err := api.Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return base.Result{}, err
		}
		if !a.owns(obj, pkg) || obj.GetDeletionTimestamp() != nil {
			continue
		}
		uid, rv := obj.GetUID(), obj.GetResourceVersion()
		if err := api.Delete(ctx, name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &rv}}); err != nil {
			return base.Result{}, err
		}
		state = base.Pending
	}
	return base.Result{State: state}, nil
}
