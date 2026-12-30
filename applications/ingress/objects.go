package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"reflect"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

const owner = "ingress.chomage.dev/managed"

type pass struct {
	*reconciler
	context.Context
	class       *u.Unstructured
	tlsIndex    *certificateIndex
	permissions *grantIndex
	changed     bool
	retry       error // Non-routing API errors reported after publishing the snapshot.
	wanted      map[schema.GroupVersionResource]map[string]bool

	retainBindings map[string]object // Expected specs while Gateways are unavailable.
}

func (p *pass) api(g schema.GroupVersionResource) dynamic.ResourceInterface {
	if g == gateways || g == certificates || g == secrets {
		return p.client.Resource(g).Namespace(ns)
	}
	return p.client.Resource(g)
}

func (p *pass) ensure(g schema.GroupVersionResource, kind, name string, spec object) (*u.Unstructured, error) {
	if p.wanted[g] == nil {
		p.wanted[g] = map[string]bool{}
	}
	p.wanted[g][name] = true
	ref := meta.NewControllerRef(p.class, classes.GroupVersion().WithKind("GatewayClass"))
	ref.BlockOwnerDeletion = nil
	api := p.api(g)
	current, err := api.Get(p, name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		desired := &u.Unstructured{Object: object{"apiVersion": g.GroupVersion().String(), "kind": kind, "spec": spec}}
		desired.SetName(name)
		desired.SetOwnerReferences([]meta.OwnerReference{*ref})
		desired.SetLabels(map[string]string{owner: "true"})
		if g == certificates || g == gateways {
			desired.SetNamespace(ns)
		}
		created, err := api.Create(p, desired, meta.CreateOptions{})
		if err == nil {
			p.changed = true
		}
		return created, err
	}
	if err != nil {
		return nil, err
	}
	if current.GetLabels()[owner] != "true" || current.GetDeletionTimestamp() != nil {
		return nil, fmt.Errorf("%s/%s is unavailable or owned by another writer", kind, name)
	}
	if g != firewallRules && len(current.GetOwnerReferences()) == 0 {
		// Upgrade previously label-only resources without replacing their UIDs.
		current.SetOwnerReferences([]meta.OwnerReference{*ref})
	} else if !meta.IsControlledBy(current, p.class) {
		return nil, fmt.Errorf("%s/%s belongs to another owner", kind, name)
	} else if reflect.DeepEqual(current.Object["spec"], spec) {
		return current, nil
	}
	current.Object["spec"] = spec
	updated, err := api.Update(p, current, meta.UpdateOptions{})
	if err == nil {
		p.changed = true
	}
	return updated, err
}

func (p *pass) prune(g schema.GroupVersionResource) error {
	api := p.api(g)
	list, err := api.List(p, meta.ListOptions{LabelSelector: owner + "=true"})
	if g == firewallRules && len(p.firewallSources) == 0 && apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, item := range list.Items {
		if !meta.IsControlledBy(&item, p.class) || item.GetLabels()[owner] != "true" || p.wanted[g][item.GetName()] || item.GetDeletionTimestamp() != nil {
			continue
		}
		if g == bindings {
			if spec, ok := p.retainBindings[item.GetName()]; ok && reflect.DeepEqual(item.Object["spec"], spec) {
				continue
			}
		}
		uid, version := item.GetUID(), item.GetResourceVersion()
		if err := api.Delete(p, item.GetName(), meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &uid, ResourceVersion: &version}}); err != nil {
			return err
		}
		p.changed = true
	}
	return nil
}

func (p *pass) status(g schema.GroupVersionResource, item *u.Unstructured, desired object) error {
	if reflect.DeepEqual(item.Object["status"], desired) {
		return nil
	}
	copy := item.DeepCopy()
	copy.Object["status"] = desired
	_, err := p.client.Resource(g).Namespace(item.GetNamespace()).UpdateStatus(p, copy, meta.UpdateOptions{})
	if err == nil {
		p.changed = true
	}
	return err
}

func conditions(item *u.Unstructured, previous []any, kind, reason string, ok bool) object {
	state := "False"
	if ok {
		state = "True"
	}
	stamp := time.Now().UTC().Format(time.RFC3339)
	for _, raw := range previous {
		c := raw.(object)
		if c["type"] == kind && c["status"] == state {
			stamp = c["lastTransitionTime"].(string)
		}
	}
	return object{"type": kind, "status": state, "reason": reason, "message": reason, "observedGeneration": item.GetGeneration(), "lastTransitionTime": stamp}
}

func accepted(item *u.Unstructured) object {
	old, _, _ := u.NestedSlice(item.Object, "status", "conditions")
	return object{"conditions": []any{conditions(item, old, "Accepted", "Accepted", true)}}
}

func hostnameID(host string) string {
	return fmt.Sprintf("ingress-%x", sha256.Sum256([]byte(host)))[:40]
}

func current(obj *u.Unstructured, reason string) bool {
	gen, _, _ := u.NestedInt64(obj.Object, "status", "observedGeneration")
	actual, _, _ := u.NestedString(obj.Object, "status", "reason")
	return obj.GetGeneration() == gen && actual == reason
}

func gatewaySpec(hosts []string, refs map[string]secretRef) object {
	allowed := object{"namespaces": object{"from": "All"}, "kinds": []any{object{"group": group, "kind": "HTTPRoute"}}}
	listeners := []any{object{"name": "http", "protocol": "HTTP", "port": int64(80), "allowedRoutes": allowed}}
	for _, h := range hosts {
		name := hostnameID(h)
		ref := refs[h]
		if ref.name == "" {
			continue
		}
		target := object{"group": "", "kind": "Secret", "name": ref.name}
		if ref.namespace != ns {
			target["namespace"] = ref.namespace
		}
		listeners = append(listeners, object{"name": name, "hostname": h, "protocol": "HTTPS", "port": int64(443), "allowedRoutes": allowed, "tls": object{
			"mode": "Terminate", "certificateRefs": []any{target},
		}})
	}
	return object{"gatewayClassName": "chomage", "listeners": listeners}
}
