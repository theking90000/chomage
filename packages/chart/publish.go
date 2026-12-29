package chart

import (
	"context"
	"embed"
	"reflect"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/kubernetes"
	"github.com/theking90000/chomage/packages/publish"
	"github.com/theking90000/chomage/packages/resources"
)

//go:embed crds/*.yaml
var definitions embed.FS

func Resources() base.Reconciler { return resources.Definitions(definitions) }

// Publish copies explicit workstation declarations to the durable API.
// Absence from a local checkout never authorizes deleting a cluster package.
func Publish() base.Reconciler { return publisher{} }

type publisher struct{}

const managed = "packages.chomage.dev/published"

func (publisher) Reconcile(ctx context.Context) (base.Result, error) {
	source, err := resources.ClientFromContext(ctx)
	if err != nil {
		return base.Result{}, err
	}
	target, err := kubernetes.ClientFromContext(ctx)
	if err != nil {
		return base.Result{}, err
	}
	defer target.Close()
	return publishTo(ctx, source, target)
}

func publishTo(ctx context.Context, source, target dynamic.Interface) (base.Result, error) {
	// Seed the same field manager used by Resources until the operator starts.
	data, err := definitions.ReadFile("crds/packages.yaml")
	if err != nil {
		return base.Result{}, err
	}
	var defs publish.Declarations
	if err := defs.Decode(string(data)); err != nil {
		return base.Result{}, err
	}
	crds := target.Resource(schema.GroupVersionResource{Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"})
	for i := range defs {
		d := &defs[i]
		live, err := crds.Get(ctx, d.GetName(), metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			d.SetResourceVersion("0")
			_, err = crds.Apply(ctx, d.GetName(), d, metav1.ApplyOptions{FieldManager: "chomage-definitions"})
			return base.Result{State: base.Pending}, err
		}
		if err != nil {
			return base.Result{}, err
		}
		if !condition(live, "Established") {
			return waiting(d.GetName() + " is establishing"), nil
		}
	}
	for _, gvr := range []schema.GroupVersionResource{repositories, packages} {
		list, err := source.Resource(gvr).List(ctx, metav1.ListOptions{})
		if err != nil {
			return base.Result{}, err
		}
		api := target.Resource(gvr)
		for i := range list.Items {
			obj := &list.Items[i]
			if obj.GetDeletionTimestamp() != nil {
				continue
			}
			live, err := api.Get(ctx, obj.GetName(), metav1.GetOptions{})
			switch {
			case apierrors.IsNotFound(err):
				want := &unstructured.Unstructured{Object: map[string]any{"spec": obj.Object["spec"]}}
				want.SetGroupVersionKind(obj.GroupVersionKind())
				want.SetName(obj.GetName())
				want.SetAnnotations(map[string]string{managed: "true"})
				_, err = api.Create(ctx, want, metav1.CreateOptions{})
			case err != nil:
				return base.Result{}, err
			case live.GetDeletionTimestamp() != nil:
				return waiting(obj.GetName() + " is terminating"), nil
			case reflect.DeepEqual(live.Object["spec"], obj.Object["spec"]):
				continue
			case live.GetAnnotations()[managed] != "true":
				return base.Result{State: base.Blocked, Message: obj.GetName() + " is managed outside this publisher"}, nil
			default:
				live.Object["spec"] = obj.Object["spec"]
				_, err = api.Update(ctx, live, metav1.UpdateOptions{})
			}
			return base.Result{State: base.Pending}, err
		}
	}
	return base.Result{State: base.Converged}, nil
}
