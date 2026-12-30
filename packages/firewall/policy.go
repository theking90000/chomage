package firewall

import (
	"context"
	"crypto/sha256"
	"embed"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"reflect"
	"slices"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/controller"
	"github.com/theking90000/chomage/packages/kubernetes"
	"github.com/theking90000/chomage/packages/resources"
)

//go:embed crds/firewallpolicies.yaml
var policyDefinitions embed.FS

var policies = rules.GroupVersion().WithResource("firewallpolicies")
var nodeResource = schema.GroupVersionResource{Version: "v1", Resource: "nodes"}
var pods = schema.GroupVersionResource{Version: "v1", Resource: "pods"}

// Policies maintains one FirewallRule per selected node. The rules reconciler
// independently verifies each host change and owns withdrawal on Talos.
func Policies() base.Reconciler {
	return compose.Sequential{resources.Definitions(policyDefinitions), kubernetes.Reconciler(reconcilePolicies)}
}

// PolicyWatches includes node address changes so the leader needs only one Node watch.
func PolicyWatches() []controller.Watch {
	return []controller.Watch{
		{Resource: policies, GenerationOnly: true},
		{Resource: nodeResource, Revision: func(n *unstructured.Unstructured) string {
			return fmt.Sprintf("%v/%v/%t", n.GetLabels(), sourceAddresses(n, true), n.GetDeletionTimestamp() != nil)
		}},
		{Resource: pods, Revision: func(p *unstructured.Unstructured) string {
			return fmt.Sprintf("%v/%v", p.GetLabels(), sourceAddresses(p, false))
		}},
	}
}

// Pod readiness may itself depend on connectivity. A host-network pod would
// authorize the whole node, so node addresses require an explicit selector.
func sourceAddresses(obj *unstructured.Unstructured, node bool) []string {
	if obj.GetDeletionTimestamp() != nil {
		return nil
	}
	field, key := "addresses", "address"
	if !node {
		host, _, _ := unstructured.NestedBool(obj.Object, "spec", "hostNetwork")
		phase, _, _ := unstructured.NestedString(obj.Object, "status", "phase")
		if host || phase == "Succeeded" || phase == "Failed" {
			return nil
		}
		field, key = "podIPs", "ip"
	}
	ips, _, _ := unstructured.NestedSlice(obj.Object, "status", field)
	var out []string
	for _, entry := range ips {
		m, _ := entry.(map[string]any)
		if node && m["type"] != "InternalIP" {
			continue
		}
		raw, _ := m[key].(string)
		if ip, err := netip.ParseAddr(raw); err == nil && ip.IsGlobalUnicast() && !ip.Is4In6() {
			out = append(out, netip.PrefixFrom(ip, ip.BitLen()).String())
		}
	}
	return out
}

type policySpec struct {
	NodeSelector metav1.LabelSelector `json:"nodeSelector"`
	Protocol     string               `json:"protocol"`
	Ports        []int64              `json:"ports"`
	Sources      []struct {
		Namespace    string                `json:"namespace"`
		NodeSelector *metav1.LabelSelector `json:"nodeSelector"`
		PodSelector  *metav1.LabelSelector `json:"podSelector"`
	} `json:"sources"`
}

func (s policySpec) resolve(ctx context.Context, k dynamic.Interface) ([]string, error) {
	addresses := map[string]bool{}
	for _, src := range s.Sources {
		var api dynamic.ResourceInterface
		match := src.PodSelector
		if src.NodeSelector != nil {
			api = k.Resource(nodeResource)
			match = src.NodeSelector
		} else if src.Namespace != "" {
			api = k.Resource(pods).Namespace(src.Namespace)
		}
		selector, err := metav1.LabelSelectorAsSelector(match)
		if err != nil {
			return nil, err
		}
		if api == nil || match == nil || selector.Empty() {
			return nil, errors.New("expected a non-empty source selector")
		}
		list, err := api.List(ctx, metav1.ListOptions{LabelSelector: selector.String()})
		if err != nil {
			return nil, err
		}
		for i := range list.Items {
			for _, ip := range sourceAddresses(&list.Items[i], src.NodeSelector != nil) {
				addresses[ip] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(addresses)), nil
}

func reconcilePolicies(ctx context.Context, k dynamic.Interface) (base.Result, error) {
	list, err := k.Resource(policies).List(ctx, metav1.ListOptions{})
	if err != nil {
		return base.Result{}, err
	}
	if len(list.Items) == 0 {
		return base.Result{State: base.Converged}, nil
	}
	existing, err := k.Resource(rules).List(ctx, metav1.ListOptions{})
	if err != nil {
		return base.Result{}, err
	}
	var results []base.Result
	var errs []error
	for i := range list.Items {
		policy := &list.Items[i]
		// Kubernetes garbage collection withdraws children on policy deletion.
		if policy.GetDeletionTimestamp() != nil {
			continue
		}
		result, err := syncPolicy(ctx, k, policy, existing.Items)
		if err != nil {
			errs = append(errs, fmt.Errorf("FirewallPolicy/%s: %w", policy.GetName(), err))
		}
		results = append(results, result)
	}
	return compose.Merge(results...), errors.Join(errs...)
}

func syncPolicy(ctx context.Context, k dynamic.Interface, p *unstructured.Unstructured, existing []unstructured.Unstructured) (base.Result, error) {
	var s policySpec
	raw, ok := p.Object["spec"].(map[string]any)
	if !ok || p.GetUID() == "" || runtime.DefaultUnstructuredConverter.FromUnstructured(raw, &s) != nil {
		return base.Result{}, errors.New("invalid policy")
	}
	selector, err := metav1.LabelSelectorAsSelector(&s.NodeSelector)
	if err != nil {
		return base.Result{}, err
	}
	nodes, err := k.Resource(nodeResource).List(ctx, metav1.ListOptions{LabelSelector: selector.String()})
	if err != nil {
		return base.Result{}, err
	}
	sources, err := s.resolve(ctx, k)
	if err != nil {
		return base.Result{}, err
	}
	result := base.Result{State: base.Converged}
	if len(sources) > 256 {
		// Never retain an obsolete grant or choose an arbitrary subset.
		sources = nil
		result = base.Result{State: base.Blocked, Message: "FirewallPolicy/" + p.GetName() + " exceeds 256 source IPs"}
	}
	desired := map[string]string{}
	if len(sources) > 0 {
		for i := range nodes.Items {
			n := &nodes.Items[i]
			if n.GetDeletionTimestamp() == nil {
				// A recreated Node needs its own rule. The previous rule's
				// finalizer still guards cleanup on its original Talos hardware.
				if n.GetUID() == "" {
					return base.Result{}, fmt.Errorf("Node/%s has no UID", n.GetName())
				}
				name := fmt.Sprintf("policy-%x", sha256.Sum256([]byte(string(p.GetUID())+"/"+string(n.GetUID()))))
				desired[name] = n.GetName()
			}
		}
	}
	grant := spec{Protocol: s.Protocol, Ports: s.Ports, Sources: sources}
	changes, err := syncChildren(ctx, k.Resource(rules), p, existing, desired, grant)
	return compose.Merge(result, changes), err
}

func syncChildren(ctx context.Context, api dynamic.ResourceInterface, p *unstructured.Unstructured, existing []unstructured.Unstructured, desired map[string]string, grant spec) (base.Result, error) {
	result := base.Result{State: base.Converged}
	var errs []error
	current := map[string]*unstructured.Unstructured{}
	for i := range existing {
		rule := &existing[i]
		if !metav1.IsControlledBy(rule, p) {
			continue
		}
		name := rule.GetName()
		if _, ok := desired[name]; ok {
			current[name] = rule
			continue
		}
		if rule.GetDeletionTimestamp() != nil {
			continue
		}
		uid, rv := rule.GetUID(), rule.GetResourceVersion()
		if err := api.Delete(ctx, name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &rv}}); err != nil {
			errs = append(errs, err)
		} else {
			result.State = base.Pending
		}
	}
	for name, machine := range desired {
		grant.Machine = machine
		want, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&grant)
		if err != nil {
			return base.Result{}, err
		}
		obj := current[name]
		if obj == nil {
			obj = &unstructured.Unstructured{Object: map[string]any{"apiVersion": rules.GroupVersion().String(), "kind": "FirewallRule", "spec": want}}
			obj.SetName(name)
			obj.SetOwnerReferences([]metav1.OwnerReference{*metav1.NewControllerRef(p, policies.GroupVersion().WithKind("FirewallPolicy"))})
			_, err = api.Create(ctx, obj, metav1.CreateOptions{})
		} else if obj.GetDeletionTimestamp() != nil {
			result = compose.Merge(result, base.Result{State: base.Unknown, Message: "Waiting for FirewallRule/" + name + " to be removed"})
			continue
		} else if !reflect.DeepEqual(obj.Object["spec"], want) {
			obj.Object["spec"] = want
			_, err = api.Update(ctx, obj, metav1.UpdateOptions{})
		} else {
			continue
		}
		if err != nil {
			errs = append(errs, err)
		} else {
			result.State = base.Pending
		}
	}
	return result, errors.Join(errs...)
}
