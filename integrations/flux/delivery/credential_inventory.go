package delivery

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/theking90000/chomage/applications/core/api"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

// Include retained namespaces even after withdrawal of the last request.
// Never infer that a namespace belongs to us from its name alone.
func (k client) credentialNames(ctx context.Context) ([]string, error) {
	list, err := k.list(ctx, "v1", "Namespace", "/api/v1/namespaces")
	if err != nil {
		return nil, err
	}
	names := map[string]bool{}
	for name := range k.config.KeyDeliveries {
		names[name] = true
	}
	for _, ns := range list {
		labels := child(child(ns, "metadata"), "labels")
		if labels[flux.OwnerLabel] != flux.Owner || labels[flux.InstanceLabel] != k.config.Cluster.Trust.SystemUID {
			continue
		}
		name := field(labels, flux.CredentialLabel)
		id := field(ns, "metadata", "name")
		if name == "" && !strings.HasPrefix(id, "chomage-key-") {
			continue
		}
		if !coreapi.OpaqueKeyName(name) || id != flux.CredentialNamespace(name).Metadata.Name || !coreapi.UUID(field(ns, "metadata", "uid")) {
			return nil, errConsumer
		}
		uid := field(ns, "metadata", "uid")
		if previous := k.uids["Namespace//"+id]; previous != "" && previous != uid {
			return nil, errConcurrent
		}
		k.uids["Namespace//"+id] = uid
		names[name] = true
	}
	return slices.Sorted(maps.Keys(names)), nil
}

// A Pod observer can check the binding annotation and readiness. No
// installer, even one that only creates Deployments, belongs here.
func (k client) checkObservers(ctx context.Context, ns string) error {
	bindings, err := k.list(ctx, rbac, "RoleBinding", collection(kubernetes.Resource(rbac, "RoleBinding", ns, "", nil)))
	if err != nil {
		return err
	}
	for _, binding := range bindings {
		name := field(binding, "roleRef", "name")
		if field(binding, "roleRef", "kind") != "Role" || !coreapi.Name(strings.TrimPrefix(name, accessPrefix)) {
			return errConsumer
		}
		role, err := k.get(ctx, kubernetes.Resource(rbac, "Role", ns, name, nil))
		rules, _ := role["rules"].([]any)
		if err != nil || len(rules) == 0 {
			return errConsumer
		}
		for _, rule := range rules {
			r, _ := rule.(kubernetes.Fields)
			groups, _ := r["apiGroups"].([]any)
			resources, _ := r["resources"].([]any)
			verbs, _ := r["verbs"].([]any)
			if len(groups) != 1 || groups[0] != "" || len(resources) != 1 || resources[0] != "pods" || len(verbs) == 0 {
				return errConsumer
			}
			for _, verb := range verbs {
				if verb != "get" && verb != "list" && verb != "watch" {
					return errConsumer
				}
			}
		}
	}
	return nil
}

type credentialState struct {
	namespaceUID                      string
	secrets                           map[string]action
	active                            consumer
	pod                               action
	terminating, gated, failed, ready bool
}

// Validate even obsolete objects before planning removal. Retain only the
// identity and delete preconditions, never the projected bytes.
func (k client) observeCredential(ctx context.Context, space kubernetes.Object) (credentialState, error) {
	var s credentialState
	live, err := k.stable(ctx, space)
	if err != nil || live == nil {
		return s, err
	}
	if change, err := inspect(space, live); err != nil || change != nil {
		return s, errConsumer
	}
	s.namespaceUID = field(live, "metadata", "uid")
	ns := space.Metadata.Name
	if err := k.checkObservers(ctx, ns); err != nil {
		return s, fmt.Errorf("check for unexpected RoleBindings in %s, %w", ns, err)
	}
	s.secrets = map[string]action{}
	for _, kind := range []string{"Pod", "Secret"} {
		items, err := k.list(ctx, "v1", kind, collection(kubernetes.Resource("v1", kind, ns, "", nil)))
		if err != nil || kind == "Pod" && len(items) > 1 {
			return s, errConsumer
		}
		for _, item := range items {
			if item["apiVersion"] != nil && item["apiVersion"] != "v1" || item["kind"] != nil && item["kind"] != kind {
				return s, errConsumer
			}
			item["apiVersion"], item["kind"] = "v1", kind
			if kind == "Pod" && child(item, "metadata")["deletionTimestamp"] != nil {
				s.terminating = true
				return s, nil
			}
			var b consumer
			if json.Unmarshal([]byte(field(item, "metadata", "annotations", credentialBinding)), &b) != nil || b.Key != space.Metadata.Labels[flux.CredentialLabel] || !b.valid() {
				return s, errConsumer
			}
			var o kubernetes.Object
			if kind == "Pod" {
				s.gated = child(item, "spec")["schedulingGates"] != nil
				o = k.consumerPod(b, s.gated)
			} else {
				data := field(item, "data", "credential")
				if data == "" || s.secrets[b.secretName()].uid != "" {
					return s, errConsumer
				}
				o = k.payload(b, data)
			}
			if change, err := inspect(o, item); err != nil || change != nil {
				return s, errConsumer
			}
			k.uids[key(o)] = field(item, "metadata", "uid")
			if kind == "Secret" {
				o.Fields = nil
				s.secrets[b.secretName()] = *conditional(o, item)
			} else {
				s.active = b
				s.pod = *conditional(o, item)
				phase := field(item, "status", "phase")
				s.failed = phase == "Failed" || phase == "Succeeded"
				s.ready = !s.gated && consumed(item)
			}
		}
	}
	return s, nil
}
