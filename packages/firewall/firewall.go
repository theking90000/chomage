// Package firewall reconciles cluster-scoped FirewallRules on Talos nodes.
package firewall

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"net/netip"
	"reflect"
	"slices"
	"time"

	"github.com/siderolabs/talos/pkg/machinery/client"
	"github.com/siderolabs/talos/pkg/machinery/config/types/network"
	"github.com/siderolabs/talos/pkg/machinery/nethelpers"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/util/workqueue"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/kubernetes"
	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/packages/talos"
)

//go:embed crds/*.yaml
var definitions embed.FS

var rules = schema.GroupVersionResource{Group: "networking.chomage.dev", Version: "v1", Resource: "firewallrules"}
var nodes = schema.GroupVersionResource{Version: "v1", Resource: "nodes"}

var errIdentity = errors.New("Talos hardware UUID missing, invalid or different from the original machine")

const finalizer = "networking.chomage.dev/firewall"

func New() base.Reconciler {
	return compose.Sequential{resources.Definitions(definitions), kubernetes.Reconciler(reconcile)}
}

type machineAPI interface {
	MachineConfiguration(context.Context, string) ([]byte, string, error)
	Apply(context.Context, []byte, talos.ApplyMode, bool) error
}

func reconcile(ctx context.Context, k dynamic.Interface) (base.Result, error) {
	list, err := k.Resource(rules).List(ctx, metav1.ListOptions{})
	if err != nil {
		return base.Result{}, err
	}
	if len(list.Items) == 0 {
		return base.Result{State: base.Converged}, nil
	}
	api, err := talos.ClientFromContext(ctx)
	if err != nil {
		return base.Result{}, err
	}
	defer api.Close()
	return syncRules(ctx, k, api, list.Items)
}

// Serialize edits to each machine's full configuration. Different machines
// can progress independently, with one shared timeout per machine.
func syncRules(ctx context.Context, k dynamic.Interface, api machineAPI, items []unstructured.Unstructured) (base.Result, error) {
	byMachine := map[string][]int{}
	for i := range items {
		name, _, _ := unstructured.NestedString(items[i].Object, "spec", "machine")
		byMachine[name] = append(byMachine[name], i)
	}
	groups := slices.Collect(maps.Values(byMachine))
	results := make([]base.Result, len(items))
	errs := make([]error, len(items))
	workqueue.ParallelizeUntil(ctx, 4, len(groups), func(group int) {
		// Do not always leave the same rules behind when a machine is slow.
		indices := groups[group]
		rand.Shuffle(len(indices), func(i, j int) { indices[i], indices[j] = indices[j], indices[i] })
		deadline := time.Now().Add(15 * time.Second)
		for _, i := range indices {
			if ctx.Err() != nil {
				return
			}
			obj := &items[i]
			result, err := syncRule(ctx, k, api, obj, deadline)
			if err != nil {
				errs[i] = fmt.Errorf("FirewallRule/%s: %w", obj.GetName(), err)
			}
			results[i] = result
		}
	})
	return compose.Merge(results...), errors.Join(ctx.Err(), errors.Join(errs...))
}

func syncRule(ctx context.Context, k dynamic.Interface, api machineAPI, obj *unstructured.Unstructured, deadline time.Time) (base.Result, error) {
	resource := k.Resource(rules)
	deleting := obj.GetDeletionTimestamp() != nil
	owned := slices.Contains(obj.GetFinalizers(), finalizer)
	if deleting && !owned {
		return base.Result{State: base.Converged}, nil
	}
	// Keep the outer context available to report a machine timeout.
	target, cancel := context.WithDeadline(ctx, deadline)
	bound, _, _ := unstructured.NestedString(obj.Object, "status", "hardwareUUID")
	changed, id, err := configure(target, k, api, obj, bound)
	cancel()
	if err == nil && !owned {
		// Persist identity before claiming cleanup or making a Talos write.
		if bound == "" {
			obj.Object["status"] = map[string]any{"hardwareUUID": id, "ready": false}
			saved, err := resource.UpdateStatus(ctx, obj, metav1.UpdateOptions{})
			if err != nil {
				return base.Result{}, err
			}
			if recorded, _, _ := unstructured.NestedString(saved.Object, "status", "hardwareUUID"); recorded != id {
				return base.Result{}, errIdentity
			}
			obj = saved
		}
		obj.SetFinalizers(append(obj.GetFinalizers(), finalizer))
		_, err = resource.Update(ctx, obj, metav1.UpdateOptions{})
		return base.Result{State: base.Pending}, err
	}
	if deleting && err == nil && !changed {
		obj.SetFinalizers(slices.DeleteFunc(obj.GetFinalizers(), func(s string) bool { return s == finalizer }))
		_, err = resource.Update(ctx, obj, metav1.UpdateOptions{})
		return base.Result{State: base.Pending}, err
	}
	result := base.Result{State: base.Converged}
	if errors.Is(err, errIdentity) {
		result.State = base.Blocked
		result.Message = err.Error()
		err = nil
	} else if err != nil {
		result.State = base.Unknown
		result.Message = err.Error()
	} else if changed {
		result.State = base.Pending
		result.Message = "Waiting for Talos configuration readback"
	}
	status := map[string]any{"ready": result.State == base.Converged, "message": result.Message, "observedGeneration": obj.GetGeneration()}
	if bound != "" {
		status["hardwareUUID"] = bound
	}
	if !reflect.DeepEqual(obj.Object["status"], status) {
		obj.Object["status"] = status
		_, writeErr := resource.UpdateStatus(ctx, obj, metav1.UpdateOptions{})
		err = errors.Join(err, writeErr)
	}
	return result, err
}

type spec struct {
	Machine  string   `json:"machine"`
	Protocol string   `json:"protocol"`
	Ports    []int64  `json:"ports"`
	Sources  []string `json:"sources"`
}

func (s spec) rule(name string) (*network.RuleConfigV1Alpha1, error) {
	rule := network.NewRuleConfigV1Alpha1()
	rule.MetaName = name
	switch s.Protocol {
	case "tcp":
		rule.PortSelector.Protocol = nethelpers.ProtocolTCP
	case "udp":
		rule.PortSelector.Protocol = nethelpers.ProtocolUDP
	default:
		return nil, errors.New("invalid protocol")
	}
	if len(s.Ports) == 0 || len(s.Sources) == 0 {
		return nil, errors.New("ports and sources are required")
	}
	for _, p := range s.Ports {
		if p < 1 || p > 65535 {
			return nil, errors.New("invalid port")
		}
		rule.PortSelector.Ports = append(rule.PortSelector.Ports, network.PortRange{Lo: uint16(p), Hi: uint16(p)})
	}
	for _, raw := range s.Sources {
		prefix, err := netip.ParsePrefix(raw)
		if err != nil || prefix != prefix.Masked() || prefix.Addr().Is4In6() {
			return nil, errors.New("invalid source network")
		}
		rule.Ingress = append(rule.Ingress, network.IngressRule{Subnet: prefix})
	}
	return rule, nil
}

func configure(ctx context.Context, k dynamic.Interface, api machineAPI, obj *unstructured.Unstructured, bound string) (bool, string, error) {
	if err := ctx.Err(); err != nil {
		return false, "", err
	}
	var s spec
	raw, _, err := unstructured.NestedMap(obj.Object, "spec")
	if err != nil || runtime.DefaultUnstructuredConverter.FromUnstructured(raw, &s) != nil || s.Machine == "" || obj.GetUID() == "" {
		return false, "", errors.New("invalid FirewallRule")
	}
	name := "chomage-firewall-" + string(obj.GetUID())
	var desired *network.RuleConfigV1Alpha1
	if obj.GetDeletionTimestamp() == nil {
		desired, err = s.rule(name)
		if err != nil {
			return false, "", err
		}
	}
	ip, err := internalIP(ctx, k, s.Machine)
	if err != nil {
		return false, "", err
	}
	ctx = client.WithNode(ctx, ip)
	current, id, err := api.MachineConfiguration(ctx, s.Machine)
	if err != nil {
		return false, "", err
	}
	defer clear(current)
	owned := slices.Contains(obj.GetFinalizers(), finalizer)
	if !talos.ValidUUID(id) || (owned || bound != "") && id != bound {
		return false, "", errIdentity
	}
	change, err := talos.EditNetworkRule(current, name, desired)
	if err != nil || change == nil {
		return false, id, err
	}
	defer clear(change)
	// Talos accepts a full configuration. Recheck the baseline after preview
	// to avoid reverting a concurrent enrollment or another rule.
	if err := api.Apply(ctx, change, talos.NoReboot, true); err != nil {
		return false, "", err
	}
	// Only claim cleanup after a valid preview on a reachable machine.
	if !owned {
		return false, id, nil
	}
	live, err := k.Resource(rules).Get(ctx, obj.GetName(), metav1.GetOptions{})
	if err != nil {
		return false, "", err
	}
	if live.GetResourceVersion() != obj.GetResourceVersion() || live.GetUID() != obj.GetUID() {
		return false, "", errors.New("FirewallRule changed during preview")
	}
	latest, latestID, err := api.MachineConfiguration(ctx, s.Machine)
	if err != nil {
		return false, "", err
	}
	defer clear(latest)
	if latestID != bound {
		return false, "", errIdentity
	}
	if !bytes.Equal(current, latest) {
		return false, "", errors.New("Talos configuration changed during preview")
	}
	if err := api.Apply(ctx, change, talos.NoReboot, false); err != nil {
		return false, "", err
	}
	return true, id, nil
}

func internalIP(ctx context.Context, k dynamic.Interface, machine string) (string, error) {
	node, err := k.Resource(nodes).Get(ctx, machine, metav1.GetOptions{})
	if err != nil {
		return "", err
	}
	return nodeInternalIP(node)
}

func nodeInternalIP(node *unstructured.Unstructured) (string, error) {
	addresses, _, err := unstructured.NestedSlice(node.Object, "status", "addresses")
	if err != nil {
		return "", err
	}
	for _, address := range addresses {
		entry, _ := address.(map[string]any)
		raw, _ := entry["address"].(string)
		if ip, err := netip.ParseAddr(raw); entry["type"] == "InternalIP" && err == nil {
			return ip.String(), nil
		}
	}
	return "", errors.New("node has no internal IP")
}
