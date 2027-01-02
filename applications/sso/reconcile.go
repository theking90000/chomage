package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"

	"github.com/theking90000/chomage/base"
	"go.yaml.in/yaml/v4"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
)

const discovered = "sso.chomage.dev/discovered"

type reconciler struct {
	api               dynamic.Interface
	namespace, issuer string
	username, email   string
}

// A pass has no cached identity state. Preserve independent failures while
// allowing unrelated clients, users and grants to progress.
type pass struct {
	reconciler
	ctx      context.Context
	changed  bool
	blocked  []string
	failures []error
}

func (r reconciler) Reconcile(ctx context.Context) (base.Result, error) {
	p := pass{reconciler: r, ctx: ctx}
	inventory := map[resource][]*object{}
	for _, res := range []resource{configs, clients, users, groups} {
		ns := ""
		opts := meta.ListOptions{}
		if res == users || res == groups {
			ns = r.namespace
		}
		if res == configs {
			opts.LabelSelector = selector
		}
		objs, err := r.api.Resource(res).Namespace(ns).List(ctx, opts)
		if err != nil {
			return base.Result{}, fmt.Errorf("list %s: %s", res.Resource, apierrors.ReasonForError(err))
		}
		for i := range objs.Items {
			o := &objs.Items[i]
			if o.GetDeletionTimestamp() == nil {
				inventory[res] = append(inventory[res], o)
			}
		}
	}
	catalog, withdrawn := p.discover(inventory[configs], inventory[clients])
	for _, o := range inventory[users] {
		if o.GetName() == adminName || strings.EqualFold(str(spec(o), "username"), r.username) || strings.EqualFold(str(spec(o), "email"), r.email) {
			p.status(users, o, "AdminConflict")
			continue
		}
		p.status(users, o, p.ensure(o, accounts, "PocketIDUser", userSpec(o)))
	}
	grants := map[string]map[string][]string{}
	targets := logicalClients(catalog)
	resolved := map[string]fields{}
	for _, g := range inventory[groups] {
		grants[g.GetName()], resolved[g.GetName()] = groupGrants(g, catalog, targets)
	}
	claims := claimKeys(inventory[groups], grants)
	allowed := map[string][]string{}
	pending := map[string]bool{}
	for _, g := range inventory[groups] {
		name := g.GetName()
		reason := p.ensure(g, teams, "PocketIDUserGroup", groupSpec(g, grants[name], claims))
		for k := range grants[name] {
			if reason != "Ready" {
				pending[k] = true
			}
			allowed[k] = append(allowed[k], name)
		}
		p.status(groups, g, reason, resolved[name])
	}
	for _, o := range inventory[clients] {
		k := key(o)
		if withdrawn[k] {
			continue
		}
		if catalog[k] == nil {
			// Withdraw admission while a malformed or removed request is reconciled.
			p.restrict(o)
			p.status(clients, o, "InvalidClient")
			continue
		}
		// Membership and claims are separate upstream writes. Wait for both.
		if pending[k] {
			claims[k] = ""
			allowed[k] = nil
		}
		reason := p.ensure(o, policies, "PocketIDClaimMappingPolicy", policySpec(k, claims[k]))
		if reason == "Ready" {
			reason = p.ensure(o, applications, "PocketIDOIDCClient", clientSpec(o, r.namespace, allowed[k]))
		} else {
			p.restrict(o)
		}
		if pending[k] && reason == "Ready" {
			reason = "WaitingForGroups"
		}
		p.status(clients, o, reason)
	}
	if len(p.failures) > 0 {
		return base.Result{}, errors.Join(p.failures...)
	}
	if p.changed {
		return base.Result{State: base.Pending}, nil
	}
	if len(p.blocked) > 0 {
		return base.Result{State: base.Blocked, Message: fmt.Sprintf("%d unresolved SSO requests, including %s", len(p.blocked), p.blocked[0])}, nil
	}
	return base.Result{State: base.Converged}, nil
}

func (p *pass) write(o *object, res resource, err error) {
	if err != nil {
		// Admission errors can echo untrusted configuration.
		p.failures = append(p.failures, fmt.Errorf("write %s %s: %s", res.Resource, key(o), apierrors.ReasonForError(err)))
	} else {
		p.changed = true
	}
}

func (p *pass) discover(maps, requests []*object) (map[string]*object, map[string]bool) {
	withdrawn := map[string]bool{}
	sources := map[string]*object{}
	for _, cm := range maps {
		var doc fields
		raw, _, _ := u.NestedString(cm.Object, "data", "client.yaml")
		dec := yaml.NewDecoder(strings.NewReader(raw))
		err := dec.Decode(&doc)
		version := doc["version"]
		delete(doc, "version")
		if err != nil || version != "v1" || !validClient(doc) || dec.Decode(new(any)) != io.EOF {
			p.blocked = append(p.blocked, "invalid ConfigMap "+key(cm))
			continue
		}
		reason := p.ensure(cm, clients, "OIDCClient", doc)
		if reason == "InvalidClient" {
			p.blocked = append(p.blocked, "rejected ConfigMap "+key(cm))
			continue
		}
		sources[key(cm)] = cm
		if reason == "OwnershipConflict" {
			p.blocked = append(p.blocked, "ConfigMap conflict "+key(cm))
		}
	}
	catalog := map[string]*object{}
	for _, o := range requests {
		owner := meta.GetControllerOf(o)
		if owner != nil && owner.Kind == "ConfigMap" && owner.APIVersion == "v1" && owner.Name == o.GetName() && o.GetAnnotations()[discovered] == string(owner.UID) {
			source := sources[key(o)]
			if source == nil || !meta.IsControlledBy(o, source) {
				p.restrict(o)
				withdrawn[key(o)] = true
				uid, rv := o.GetUID(), o.GetResourceVersion()
				err := p.api.Resource(clients).Namespace(o.GetNamespace()).Delete(p.ctx, o.GetName(), meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &uid, ResourceVersion: &rv}})
				p.write(o, clients, err)
				continue
			}
		}
		if validClient(spec(o)) {
			catalog[key(o)] = o
		}
	}
	return catalog, withdrawn
}

func (p *pass) restrict(o *object) {
	api := p.api.Resource(applications).Namespace(o.GetNamespace())
	child, err := api.Get(p.ctx, o.GetName(), meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return
	}
	if err != nil {
		p.failures = append(p.failures, fmt.Errorf("read client %s: %s", key(o), apierrors.ReasonForError(err)))
		return
	}
	if !meta.IsControlledBy(child, o) || child.GetDeletionTimestamp() != nil {
		return
	}
	// The operator resolves the policy before applying the allowlist. Do not
	// make withdrawal depend on the very policy that failed to reconcile.
	deny := fields{"namespace": p.namespace, "name": denyName}
	if !reflect.DeepEqual(spec(child)["allowedUserGroups"], []any{}) || !reflect.DeepEqual(spec(child)["claimMappingPolicyRef"], deny) {
		spec(child)["claimMappingPolicyRef"] = deny
		spec(child)["allowedUserGroups"] = []any{}
		_, err = api.Update(p.ctx, child, meta.UpdateOptions{})
		p.write(o, applications, err)
	}
}

func (p *pass) ensure(parent *object, res resource, kind string, want fields) string {
	api := p.api.Resource(res).Namespace(parent.GetNamespace())
	child, err := api.Get(p.ctx, parent.GetName(), meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		child = &object{Object: fields{"apiVersion": res.GroupVersion().String(), "kind": kind, "spec": want}}
		if res == clients {
			child.SetAnnotations(map[string]string{discovered: string(parent.GetUID())})
		}
		child.SetName(parent.GetName())
		child.SetNamespace(parent.GetNamespace())
		owner := meta.NewControllerRef(parent, parent.GroupVersionKind())
		owner.BlockOwnerDeletion = nil
		child.SetOwnerReferences([]meta.OwnerReference{*owner})
		_, err = api.Create(p.ctx, child, meta.CreateOptions{FieldValidation: "Strict"})
		if res == clients && apierrors.IsInvalid(err) {
			return "InvalidClient"
		}
		p.write(parent, res, err)
		return "Provisioning"
	}
	if err != nil {
		p.failures = append(p.failures, fmt.Errorf("read %s %s: %s", res.Resource, key(parent), apierrors.ReasonForError(err)))
		return "ReadFailed"
	}
	if !meta.IsControlledBy(child, parent) || (res == clients && child.GetAnnotations()[discovered] != string(parent.GetUID())) {
		return "OwnershipConflict"
	}
	if child.GetDeletionTimestamp() != nil {
		return "Deleting"
	}
	if !reflect.DeepEqual(spec(child), want) {
		child.Object["spec"] = want
		_, err = api.Update(p.ctx, child, meta.UpdateOptions{FieldValidation: "Strict"})
		if res == clients && apierrors.IsInvalid(err) {
			return "InvalidClient"
		}
		p.write(parent, res, err)
		return "Provisioning"
	}
	return readiness(child)
}
func readiness(child *object) string {
	conditions, _, _ := u.NestedSlice(child.Object, "status", "conditions")
	for _, v := range conditions {
		c := v.(fields)
		if c["type"] == "Ready" && c["observedGeneration"] == child.GetGeneration() {
			if c["status"] == "True" {
				return "Ready"
			}
			return "UpstreamNotReady"
		}
	}
	return "Provisioning"
}

func (p *pass) status(res resource, o *object, reason string, extra ...any) {
	ready := "False"
	if reason == "Ready" {
		ready = "True"
	} else {
		p.blocked = append(p.blocked, o.GetKind()+" "+key(o)+" "+reason)
	}
	status := fields{"observedGeneration": o.GetGeneration(), "reason": reason,
		"conditions": append([]any{fields{"type": "Ready", "status": ready, "reason": reason}}, extra...)}
	if res == clients && reason == "Ready" {
		status["clientId"] = identity(key(o))
		status["issuer"] = p.issuer
		status["secretRef"] = fields{"name": spec(o)["secretName"]}
	}
	if reflect.DeepEqual(o.Object["status"], status) {
		return
	}
	o.Object["status"] = status
	_, err := p.api.Resource(res).Namespace(o.GetNamespace()).UpdateStatus(p.ctx, o, meta.UpdateOptions{})
	p.write(o, res, err)
}
