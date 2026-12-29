package main

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/theking90000/chomage/applications/certs/request"
	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
)

type reconciler struct{ client dynamic.Interface }

func (r reconciler) Reconcile(ctx context.Context) (base.Result, error) {
	ds, err := r.client.Resource(domains).List(ctx, metav1.ListOptions{})
	if apierrors.IsNotFound(err) {
		// DNS is required for issuance, not for installing the Certs package.
		ds = &u.UnstructuredList{}
	} else if err != nil {
		return base.Result{}, err
	}
	zones := map[string]bool{}
	for i := range ds.Items {
		d := &ds.Items[i]
		zones[d.GetName()] = d.GetDeletionTimestamp() == nil
	}
	list, err := r.client.Resource(certificates).List(ctx, metav1.ListOptions{})
	if err != nil {
		return base.Result{}, err
	}
	children, err := r.client.Resource(managed).List(ctx, metav1.ListOptions{})
	if err != nil {
		return base.Result{}, err
	}
	// A request and its same-named child count as one claimant. An empty
	// owner marks a target claimed by multiple names in the same namespace.
	owners := map[types.NamespacedName]string{}
	for _, items := range [][]u.Unstructured{list.Items, children.Items} {
		for i := range items {
			obj := &items[i]
			if obj.GetDeletionTimestamp() != nil {
				continue
			}
			secret, _, _ := u.NestedString(obj.Object, "spec", "secretName")
			key := types.NamespacedName{Namespace: obj.GetNamespace(), Name: secret}
			if previous, found := owners[key]; found && previous != obj.GetName() {
				owners[key] = ""
			} else {
				owners[key] = obj.GetName()
			}
		}
	}
	var results []base.Result
	var failures []error
	for i := range list.Items {
		c := &list.Items[i]
		if c.GetDeletionTimestamp() != nil {
			continue
		}
		res, err := r.sync(ctx, c, zones, owners)
		if err != nil {
			failures = append(failures, fmt.Errorf("Certificate %s/%s: %w", c.GetNamespace(), c.GetName(), err))
		}
		results = append(results, res)
	}
	return compose.Merge(results...), errors.Join(failures...)
}

func (r reconciler) sync(ctx context.Context, c *u.Unstructured, zones map[string]bool, owners map[types.NamespacedName]string) (base.Result, error) {
	secret, _, _ := u.NestedString(c.Object, "spec", "secretName")
	hosts, _, _ := u.NestedStringSlice(c.Object, "spec", "dnsNames")
	zone, reason := request.Zone(secret, hosts, zones)
	status := map[string]any{"observedGeneration": c.GetGeneration()}
	var err error
	if reason == "" {
		status["domain"] = zone
		if owners[types.NamespacedName{Namespace: c.GetNamespace(), Name: secret}] != c.GetName() {
			reason = "SecretConflict"
		} else {
			reason, err = r.ensure(ctx, c, secret, hosts, status)
		}
		if err != nil {
			reason = "ReconcileFailed"
		}
	}
	status["reason"] = reason
	if !reflect.DeepEqual(status, c.Object["status"]) {
		c.Object["status"] = status
		_, writeErr := r.client.Resource(certificates).Namespace(c.GetNamespace()).UpdateStatus(ctx, c, metav1.UpdateOptions{})
		return base.Result{State: base.Pending}, errors.Join(err, writeErr)
	}
	if reason == "Ready" {
		return base.Result{State: base.Converged}, nil
	}
	return base.Result{State: base.Blocked, Message: fmt.Sprintf("%s/%s: %s", c.GetNamespace(), c.GetName(), reason)}, err
}

func (r reconciler) ensure(ctx context.Context, c *u.Unstructured, secret string, hosts []string, status map[string]any) (string, error) {
	api := r.client.Resource(managed).Namespace(c.GetNamespace())
	obj, err := api.Get(ctx, c.GetName(), metav1.GetOptions{})
	missing := apierrors.IsNotFound(err)
	if err != nil && !missing {
		return "", err
	}
	if missing {
		obj = &u.Unstructured{}
		obj.SetAPIVersion("cert-manager.io/v1")
		obj.SetKind("Certificate")
		obj.SetName(c.GetName())
		obj.SetNamespace(c.GetNamespace())
		owner := metav1.NewControllerRef(c, certificates.GroupVersion().WithKind("Certificate"))
		owner.BlockOwnerDeletion = nil
		obj.SetOwnerReferences([]metav1.OwnerReference{*owner})
	} else {
		owner := metav1.GetControllerOf(obj)
		if owner == nil || owner.UID != c.GetUID() || owner.APIVersion != c.GetAPIVersion() || owner.Kind != "Certificate" || owner.Name != c.GetName() {
			return "NameConflict", nil
		}
		if obj.GetDeletionTimestamp() != nil {
			return "Deleting", nil
		}
	}
	issuer := map[string]any{"group": "cert-manager.io", "kind": "ClusterIssuer", "name": "chomage-certs"}
	oldSecret, _, _ := u.NestedString(obj.Object, "spec", "secretName")
	oldHosts, _, _ := u.NestedStringSlice(obj.Object, "spec", "dnsNames")
	oldIssuer, _, _ := u.NestedMap(obj.Object, "spec", "issuerRef")
	policy, _, _ := u.NestedString(obj.Object, "spec", "renewal", "policy")
	if missing || policy == "Disabled" || oldSecret != secret || !slices.Equal(oldHosts, hosts) || !reflect.DeepEqual(oldIssuer, issuer) {
		// Recheck the request after reading the downstream object.
		current, err := r.client.Resource(certificates).Namespace(c.GetNamespace()).Get(ctx, c.GetName(), metav1.GetOptions{})
		if err != nil {
			return "", err
		}
		if current.GetUID() != c.GetUID() || current.GetResourceVersion() != c.GetResourceVersion() || current.GetDeletionTimestamp() != nil {
			return "RequestChanged", nil
		}
		if err := u.SetNestedStringSlice(obj.Object, hosts, "spec", "dnsNames"); err != nil {
			return "", err
		}
		spec := obj.Object["spec"].(map[string]any)
		spec["secretName"], spec["issuerRef"] = secret, issuer
		if policy == "Disabled" {
			// Restore cert-manager's default automatic renewal.
			delete(spec, "renewal")
		}
		if missing {
			_, err = api.Create(ctx, obj, metav1.CreateOptions{})
		} else {
			_, err = api.Update(ctx, obj, metav1.UpdateOptions{})
		}
		return "Requested", err
	}
	conditions, _, _ := u.NestedSlice(obj.Object, "status", "conditions")
	for _, raw := range conditions {
		condition, _ := raw.(map[string]any)
		if condition["type"] != "Ready" || condition["observedGeneration"] != obj.GetGeneration() {
			continue
		}
		if expiry, ok, _ := u.NestedString(obj.Object, "status", "notAfter"); ok {
			status["notAfter"] = expiry
		}
		if condition["status"] == "True" {
			return "Ready", nil
		}
		if reason, ok := condition["reason"].(string); ok {
			status["issuerReason"] = reason
		}
	}
	return "Issuing", nil
}
