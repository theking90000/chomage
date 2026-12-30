// Package flux installs Flux Operator and maintains its FluxInstance and HelmRelease.
package flux

import (
	"context"
	_ "embed"
	"fmt"
	"reflect"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/controller"
	"github.com/theking90000/chomage/packages/kubernetes"
	"github.com/theking90000/chomage/packages/publish"
)

const (
	namespace     = "flux-system"
	operator      = "flux-operator"
	managedBy     = "app.kubernetes.io/managed-by"
	namespaceYAML = "apiVersion: v1\nkind: Namespace\nmetadata:\n  name: " + namespace + "\n---\n"
)

// The rendered flux-operator 0.65.0 chart uses the same immutable selectors
// as the HelmRelease. The standalone release manifest uses different ones.
// OCI digest: sha256:dd38b33792591c23b44e12a1ec437b0ce964793d98533fb481fb83ff9cbc05be
//
//go:embed upstream/flux-operator.yaml
var chart string

//go:embed release.yaml
var release string

var deployments = schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}

// Watches observes the availability check used during bootstrap.
func Watches() []controller.Watch {
	return []controller.Watch{
		{Resource: deployments, Namespace: namespace, FieldSelector: "metadata.name=" + operator},
	}
}

// New maintains Flux in flux-system without configuring repository sync.
func New() base.Reconciler { return kubernetes.Reconciler(reconcile) }

func reconcile(ctx context.Context, client dynamic.Interface) (base.Result, error) {
	live, err := client.Resource(deployments).Namespace(namespace).Get(ctx, operator, metav1.GetOptions{})
	desired := release
	var results []base.Result
	switch {
	case apierrors.IsNotFound(err) && !apierrors.IsUnexpectedServerError(err):
		// The Deployment comes last in the chart. An interrupted install can
		// resume by creating only the objects still missing on the next pass.
		desired = namespaceYAML + chart
	case err != nil:
		return base.Result{}, fmt.Errorf("get Deployment %s/%s: %w", namespace, operator, err)
	case !ownedByHelm(live) || live.GetDeletionTimestamp() != nil:
		return base.Result{State: base.Blocked, Message: "Flux Operator Deployment is unmanaged or terminating"}, nil
	default:
		// Helm controls the installed chart version, even if newer than ours.
		available, _, _ := unstructured.NestedInt64(live.Object, "status", "availableReplicas")
		observed, _, _ := unstructured.NestedInt64(live.Object, "status", "observedGeneration")
		if available == 0 || observed != live.GetGeneration() {
			results = append(results, base.Result{State: base.Unknown, Message: "Flux Operator Deployment is not available"})
		}
	}
	var objects publish.Declarations
	if err := objects.Decode(desired); err != nil {
		return base.Result{}, err
	}
	for i := range objects {
		result, err := ensure(ctx, client, &objects[i])
		if err != nil {
			return base.Result{}, err
		}
		results = append(results, result)
		if result.State == base.Blocked {
			break
		}
	}
	return compose.Merge(results...), nil
}

func ownedByHelm(obj *unstructured.Unstructured) bool {
	a := obj.GetAnnotations()
	return obj.GetLabels()[managedBy] == "Helm" && a["meta.helm.sh/release-name"] == operator &&
		a["meta.helm.sh/release-namespace"] == namespace
}

func ensure(ctx context.Context, client dynamic.Interface, want *unstructured.Unstructured) (base.Result, error) {
	// All kinds in the two embedded manifests have regular plurals.
	gvr, _ := meta.UnsafeGuessKindToResource(want.GroupVersionKind())
	resource := client.Resource(gvr).Namespace(want.GetNamespace())
	target := want.GetKind() + "/" + want.GetName()
	manager := want.GetLabels()[managedBy]
	live, err := resource.Get(ctx, want.GetName(), metav1.GetOptions{})
	switch {
	case apierrors.IsNotFound(err) && apierrors.IsUnexpectedServerError(err):
		return base.Result{State: base.Unknown, Message: want.GetKind() + " API is unavailable"}, nil
	case apierrors.IsNotFound(err):
		if manager == "Helm" {
			// Supply Helm's release identity so it can adopt these objects
			// without taking ownership of unrelated resources.
			a := want.GetAnnotations()
			if a == nil {
				a = make(map[string]string)
			}
			a["meta.helm.sh/release-name"] = operator
			a["meta.helm.sh/release-namespace"] = namespace
			want.SetAnnotations(a)
		}
		_, err = resource.Create(ctx, want, metav1.CreateOptions{})
	case err != nil:
		return base.Result{}, fmt.Errorf("get %s: %w", target, err)
	case live.GetDeletionTimestamp() != nil:
		return base.Result{State: base.Blocked, Message: target + " is terminating"}, nil
	case want.GetKind() == "Namespace":
		return base.Result{State: base.Converged}, nil
	case manager == "Helm" && ownedByHelm(live):
		return base.Result{State: base.Converged}, nil
	case manager != "chomage" || live.GetLabels()[managedBy] != manager:
		return base.Result{State: base.Blocked, Message: target + " is unmanaged"}, nil
	case reflect.DeepEqual(live.Object["spec"], want.Object["spec"]):
		return base.Result{State: base.Converged}, nil
	default:
		live.Object["spec"] = want.Object["spec"]
		_, err = resource.Update(ctx, live, metav1.UpdateOptions{})
	}
	if apierrors.IsNotFound(err) {
		return base.Result{State: base.Unknown, Message: target + " API or namespace is unavailable"}, nil
	}
	if err != nil {
		return base.Result{}, fmt.Errorf("write %s: %w", target, err)
	}
	return base.Result{State: base.Pending}, nil
}
