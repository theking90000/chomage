package main

import (
	"context"
	"fmt"
	"io"
	"reflect"
	"strings"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/dynamic"
)

var services = schema.GroupVersionResource{Group: "apiregistration.k8s.io", Version: "v1", Resource: "apiservices"}

// The chart supplies the desired cert-manager resources. The runner retries
// ordinary API errors, including unregistered kinds and unavailable admission.
func bootstrap(client dynamic.Interface, manifests string) (compose.Group, error) {
	var group compose.Group
	decoder := yaml.NewYAMLOrJSONDecoder(strings.NewReader(manifests), 4096)
	for {
		obj := &u.Unstructured{}
		if err := decoder.Decode(obj); err == io.EOF {
			break
		} else if err != nil {
			return nil, err
		}
		resource := map[string]string{"Certificate": "certificates", "Issuer": "issuers", "ClusterIssuer": "clusterissuers"}[obj.GetKind()]
		if resource == "" || obj.GetAPIVersion() != "cert-manager.io/v1" || obj.GetName() == "" {
			return nil, fmt.Errorf("invalid Certs bootstrap resource %s/%s", obj.GetKind(), obj.GetName())
		}
		group = append(group, managedResource{client, managed.GroupVersion().WithResource(resource), obj})
	}
	if len(group) == 0 {
		return nil, fmt.Errorf("missing CERTS_BOOTSTRAP")
	}
	return group, nil
}

type managedResource struct {
	client   dynamic.Interface
	resource schema.GroupVersionResource
	desired  *u.Unstructured
}

func (m managedResource) Reconcile(ctx context.Context) (base.Result, error) {
	// The chart's cluster-scoped APIService owns both namespaced and cluster
	// resources, so Kubernetes collects them when the Package is removed.
	owner, err := m.client.Resource(services).Get(ctx, "v1alpha1.acme.chomage.dev", metav1.GetOptions{})
	if err != nil {
		return base.Result{}, err
	}
	if owner.GetDeletionTimestamp() != nil {
		return base.Result{State: base.Blocked, Message: "solver APIService is terminating"}, nil
	}
	api := m.client.Resource(m.resource).Namespace(m.desired.GetNamespace())
	obj, err := api.Get(ctx, m.desired.GetName(), metav1.GetOptions{})
	switch {
	case apierrors.IsNotFound(err):
		obj = m.desired.DeepCopy()
		ref := metav1.NewControllerRef(owner, services.GroupVersion().WithKind("APIService"))
		ref.BlockOwnerDeletion = nil
		obj.SetOwnerReferences([]metav1.OwnerReference{*ref})
		_, err = api.Create(ctx, obj, metav1.CreateOptions{})
	case err != nil:
		return base.Result{}, err
	case obj.GetDeletionTimestamp() != nil || !metav1.IsControlledBy(obj, owner):
		return base.Result{State: base.Blocked, Message: obj.GetKind() + "/" + obj.GetName() + " is terminating or belongs to another owner"}, nil
	case reflect.DeepEqual(obj.Object["spec"], m.desired.Object["spec"]):
		return base.Result{State: base.Converged}, nil
	default:
		obj.Object["spec"] = m.desired.DeepCopy().Object["spec"]
		_, err = api.Update(ctx, obj, metav1.UpdateOptions{})
	}
	if err != nil {
		return base.Result{}, fmt.Errorf("reconcile %s/%s: %w", m.desired.GetKind(), m.desired.GetName(), err)
	}
	return base.Result{State: base.Pending}, nil
}
