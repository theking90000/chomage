// Package chart maintains Flux sources and releases for cluster Packages.
package chart

import (
	"context"
	"fmt"
	"reflect"
	"regexp"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/controller"
	"github.com/theking90000/chomage/packages/kubernetes"
)

const namespace = "chomage-system"

var (
	chartDigest  = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
	group        = schema.GroupVersion{Group: "packages.chomage.dev", Version: "v1"}
	packages     = group.WithResource("packages")
	repositories = group.WithResource("repositories")
	sources      = schema.GroupVersionResource{Group: "source.toolkit.fluxcd.io", Version: "v1", Resource: "ocirepositories"}
	releases     = schema.GroupVersionResource{Group: "helm.toolkit.fluxcd.io", Version: "v2", Resource: "helmreleases"}
)

func New() base.Reconciler { return kubernetes.Reconciler(reconcile) }

func waiting(msg string) base.Result { return base.Result{State: base.Unknown, Message: msg} }

func reconcile(ctx context.Context, client dynamic.Interface) (base.Result, error) {
	api := client.Resource(packages)
	list, err := api.List(ctx, metav1.ListOptions{})
	if apierrors.IsNotFound(err) {
		return waiting("Package API is starting"), nil
	}
	if err != nil {
		return base.Result{}, err
	}
	repos, err := client.Resource(repositories).List(ctx, metav1.ListOptions{})
	if apierrors.IsNotFound(err) {
		return waiting("Repository API is starting"), nil
	}
	if err != nil {
		return base.Result{}, err
	}
	if len(list.Items) == 0 && len(repos.Items) == 0 {
		return base.Result{State: base.Converged}, nil
	}
	namespaces := client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "namespaces"})
	if _, err := namespaces.Get(ctx, namespace, metav1.GetOptions{}); apierrors.IsNotFound(err) {
		ns := &unstructured.Unstructured{}
		ns.SetAPIVersion("v1")
		ns.SetKind("Namespace")
		ns.SetName(namespace)
		_, err = namespaces.Create(ctx, ns, metav1.CreateOptions{})
		return base.Result{State: base.Pending}, err
	} else if err != nil {
		return base.Result{}, err
	}

	var results []base.Result
	for i := range repos.Items {
		repo := &repos.Items[i]
		if repo.GetDeletionTimestamp() != nil {
			continue
		}
		r, err := registryAuth(ctx, client, repo)
		if err != nil {
			return base.Result{}, err
		}
		results = append(results, r)
	}
	for i := range list.Items {
		pkg := &list.Items[i]
		if pkg.GetDeletionTimestamp() != nil {
			continue
		}
		result, err := install(ctx, client, pkg)
		if err != nil {
			return base.Result{}, err
		}
		status := map[string]any{"ready": result.State == base.Converged, "message": result.Message, "observedGeneration": pkg.GetGeneration()}
		if !reflect.DeepEqual(pkg.Object["status"], status) {
			pkg.Object["status"] = status
			_, err = api.UpdateStatus(ctx, pkg, metav1.UpdateOptions{})
			if err != nil && !apierrors.IsConflict(err) {
				return base.Result{}, err
			}
			result.State = base.Pending
		}
		results = append(results, result)
	}
	return compose.Merge(results...), nil
}

func field(obj *unstructured.Unstructured, path ...string) string {
	value, _, _ := unstructured.NestedString(obj.Object, path...)
	return value
}

func install(ctx context.Context, client dynamic.Interface, pkg *unstructured.Unstructured) (base.Result, error) {
	name := pkg.GetName()
	want := field(pkg, "spec", "digest")
	if !chartDigest.MatchString(want) {
		return base.Result{State: base.Blocked, Message: "Package/" + name + " requires a SHA-256 chart manifest digest"}, nil
	}
	ref := field(pkg, "spec", "repositoryRef", "name")
	repo, err := client.Resource(repositories).Get(ctx, ref, metav1.GetOptions{})
	if apierrors.IsNotFound(err) || err == nil && repo.GetDeletionTimestamp() != nil {
		return base.Result{State: base.Blocked, Message: "Package/" + name + " needs Repository/" + ref}, nil
	}
	if err != nil {
		return base.Result{}, err
	}
	url := strings.TrimSuffix(field(repo, "spec", "url"), "/") + "/" + field(pkg, "spec", "chart")
	sourceSpec := map[string]any{
		"interval":      "10m",
		"url":           url,
		"ref":           map[string]any{"digest": want},
		"layerSelector": map[string]any{"mediaType": "application/vnd.cncf.helm.chart.content.v1.tar+gzip", "operation": "copy"},
	}
	if secret := pullSecret(repo); secret != "" {
		sourceSpec["secretRef"] = map[string]any{"name": secret}
	}
	source, result, err := ensure(ctx, client, pkg, sources, "OCIRepository", sourceSpec)
	if err != nil || result.State != base.Converged {
		return result, err
	}
	values, _, _ := unstructured.NestedMap(pkg.Object, "spec", "values")
	if values == nil {
		values = map[string]any{}
	}
	release, result, err := ensure(ctx, client, pkg, releases, "HelmRelease", map[string]any{
		"interval":       "10m",
		"chartRef":       map[string]any{"kind": "OCIRepository", "name": name},
		"values":         values,
		"driftDetection": map[string]any{"mode": "enabled"},
		"install":        map[string]any{"remediation": map[string]any{"retries": int64(-1)}},
		"upgrade":        map[string]any{"remediation": map[string]any{"retries": int64(-1)}},
	})
	if err != nil || result.State != base.Converged {
		return result, err
	}
	// A source digest or repository change need not change HelmRelease generation.
	revision := field(source, "status", "artifact", "revision")
	digest := revision
	if _, suffix, ok := strings.Cut(revision, "@"); ok {
		digest = suffix
	}
	if digest != want || field(release, "status", "lastAttemptedRevisionDigest") != digest {
		return waiting("HelmRelease/" + name + " is applying " + want), nil
	}
	return result, nil
}

func condition(obj *unstructured.Unstructured, kind string) bool {
	conditions, _, _ := unstructured.NestedSlice(obj.Object, "status", "conditions")
	for _, item := range conditions {
		c, _ := item.(map[string]any)
		if c["type"] == kind && c["status"] == "True" {
			gen, ok := c["observedGeneration"].(int64)
			return !ok || gen == obj.GetGeneration()
		}
	}
	return false
}

// Kubernetes garbage collection withdraws both children on Package deletion.
// Flux's HelmRelease finalizer owns uninstallation.
func ensure(ctx context.Context, client dynamic.Interface, pkg *unstructured.Unstructured, gvr schema.GroupVersionResource, kind string, spec map[string]any) (*unstructured.Unstructured, base.Result, error) {
	api := client.Resource(gvr).Namespace(namespace)
	name := pkg.GetName()
	target := kind + "/" + name
	obj, err := api.Get(ctx, name, metav1.GetOptions{})
	switch {
	case apierrors.IsNotFound(err) && apierrors.IsUnexpectedServerError(err):
		return nil, waiting(kind + " API is starting"), nil
	case apierrors.IsNotFound(err):
		want := &unstructured.Unstructured{Object: map[string]any{"spec": spec}}
		want.SetGroupVersionKind(gvr.GroupVersion().WithKind(kind))
		want.SetName(name)
		want.SetNamespace(namespace)
		want.SetOwnerReferences([]metav1.OwnerReference{*metav1.NewControllerRef(pkg, group.WithKind("Package"))})
		_, err = api.Create(ctx, want, metav1.CreateOptions{})
	case err != nil:
		return nil, base.Result{}, err
	case obj.GetDeletionTimestamp() != nil:
		return nil, waiting(target + " is terminating"), nil
	case !metav1.IsControlledBy(obj, pkg):
		return nil, base.Result{State: base.Blocked, Message: target + " belongs to another owner"}, nil
	default:
		// Leave API defaults outside the fields managed by Package intact.
		live, _, _ := unstructured.NestedMap(obj.Object, "spec")
		if live == nil {
			live = map[string]any{}
		}
		changed := false
		if gvr == sources && spec["secretRef"] == nil && live["secretRef"] != nil {
			delete(live, "secretRef")
			changed = true
		}
		for key, value := range spec {
			if !reflect.DeepEqual(live[key], value) {
				live[key] = value
				changed = true
			}
		}
		if !changed {
			generation, _, _ := unstructured.NestedInt64(obj.Object, "status", "observedGeneration")
			if generation == obj.GetGeneration() && condition(obj, "Ready") && !condition(obj, "Reconciling") {
				return obj, base.Result{State: base.Converged}, nil
			}
			if condition(obj, "Stalled") {
				return nil, base.Result{State: base.Blocked, Message: target + " stalled"}, nil
			}
			return nil, waiting(target + " is reconciling"), nil
		}
		obj.Object["spec"] = live
		_, err = api.Update(ctx, obj, metav1.UpdateOptions{})
	}
	if apierrors.IsNotFound(err) || apierrors.IsConflict(err) || apierrors.IsAlreadyExists(err) {
		return nil, waiting(target + " is changing"), nil
	}
	if err != nil {
		return nil, base.Result{}, fmt.Errorf("write %s: %s", target, apierrors.ReasonForError(err))
	}
	return nil, base.Result{State: base.Pending, Message: "published " + target}, nil
}

// Watches observes declarations and the Flux status used to verify a package.
// Package status is our own output.
func Watches() []controller.Watch {
	return []controller.Watch{
		{Resource: packages, GenerationOnly: true},
		{Resource: repositories, GenerationOnly: true},
		{Resource: sources, Namespace: namespace},
		{Resource: releases, Namespace: namespace},
	}
}
