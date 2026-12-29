package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"reflect"
	"strings"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

var services = schema.GroupVersionResource{Group: "apiregistration.k8s.io", Version: "v1", Resource: "apiservices"}

func bootstrap(client dynamic.Interface, namespace, email, server string) compose.Group {
	const (
		selfSigned = "chomage-certs-bootstrap"
		ca         = "chomage-certs-ca"
		tls        = "chomage-certs-solver"
	)
	resource := func(kind, name, ns string, spec map[string]any) managedResource {
		obj := &u.Unstructured{Object: map[string]any{"spec": spec}}
		obj.SetAPIVersion("cert-manager.io/v1")
		obj.SetKind(kind)
		obj.SetName(name)
		if ns != "" {
			obj.SetNamespace(ns)
		}
		return managedResource{client, managed.GroupVersion().WithResource(strings.ToLower(kind) + "s"), obj}
	}
	issuerRef := func(name string) map[string]any {
		return map[string]any{"group": "cert-manager.io", "kind": "Issuer", "name": name}
	}
	// Preserve the account Secret name for each ACME directory across upgrades.
	digest := sha256.Sum256([]byte(server))
	account := fmt.Sprintf("chomage-certs-account-%x", digest[:8])
	webhook := map[string]any{"groupName": "acme.chomage.dev", "solverName": "dnsbinding"}
	return compose.Group{
		resource("Issuer", selfSigned, namespace, map[string]any{"selfSigned": map[string]any{}}),
		resource("Certificate", ca, namespace, map[string]any{
			"isCA": true, "commonName": ca, "duration": "87600h",
			"secretName": ca, "issuerRef": issuerRef(selfSigned),
		}),
		resource("Issuer", ca, namespace, map[string]any{"ca": map[string]any{"secretName": ca}}),
		resource("Certificate", tls, namespace, map[string]any{
			"secretName": tls, "issuerRef": issuerRef(ca),
			"dnsNames": []any{tls + "." + namespace + ".svc"},
		}),
		resource("ClusterIssuer", "chomage-certs", "", map[string]any{
			"acme": map[string]any{
				"email": email, "server": server,
				"privateKeySecretRef": map[string]any{"name": account},
				"solvers":             []any{map[string]any{"dns01": map[string]any{"webhook": webhook}}},
			},
		}),
	}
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
