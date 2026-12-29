package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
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
	changed bool
	wanted  map[schema.GroupVersionResource]map[string]bool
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
	api := p.api(g)
	current, err := api.Get(p, name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		desired := &u.Unstructured{Object: object{"apiVersion": g.GroupVersion().String(), "kind": kind, "spec": spec}}
		desired.SetName(name)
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
	if reflect.DeepEqual(current.Object["spec"], spec) {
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
	if err != nil {
		return err
	}
	for _, item := range list.Items {
		if item.GetLabels()[owner] != "true" || p.wanted[g][item.GetName()] || item.GetDeletionTimestamp() != nil {
			continue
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

func (p *pass) certificate(s *site) error {
	name := hostnameID(s.host)
	obj, err := p.ensure(certificates, "Certificate", name, object{"secretName": name, "dnsNames": []any{s.host}})
	if err != nil {
		return err
	}
	if !current(obj, "Ready") {
		return fmt.Errorf("waiting for Certificate/%s", name)
	}
	secret, err := p.api(secrets).Get(p, name, meta.GetOptions{})
	if err != nil {
		return err
	}
	data, _, _ := u.NestedStringMap(secret.Object, "data")
	crt, _ := base64.StdEncoding.DecodeString(data["tls.crt"])
	key, _ := base64.StdEncoding.DecodeString(data["tls.key"])
	pair, err := tls.X509KeyPair(crt, key)
	if err != nil || pair.Leaf == nil || time.Now().Before(pair.Leaf.NotBefore) || !time.Now().Before(pair.Leaf.NotAfter) || pair.Leaf.VerifyHostname(s.host) != nil {
		return fmt.Errorf("invalid TLS Secret/%s for %s", name, s.host)
	}
	s.cert, s.key = crt, key
	return nil
}

func gatewaySpec(hosts []string) object {
	allowed := object{"namespaces": object{"from": "All"}, "kinds": []any{object{"group": group, "kind": "HTTPRoute"}}}
	listeners := []any{object{"name": "http", "protocol": "HTTP", "port": int64(80), "allowedRoutes": allowed}}
	for _, h := range hosts {
		name := hostnameID(h)
		listeners = append(listeners, object{"name": name, "hostname": h, "protocol": "HTTPS", "port": int64(443), "allowedRoutes": allowed, "tls": object{
			"mode": "Terminate", "certificateRefs": []any{object{"group": "", "kind": "Secret", "name": name}},
		}})
	}
	return object{"gatewayClassName": "chomage", "listeners": listeners}
}
