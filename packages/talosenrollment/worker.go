package talosenrollment

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/siderolabs/talos/pkg/machinery/constants"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/theking90000/chomage/packages/kubernetes/transport"
	"github.com/theking90000/chomage/packages/network"
	"github.com/theking90000/chomage/packages/talos"
)

// A worker kubelet cannot necessarily remove protected labels set by Talos
// as a control plane. Only retire Talos-owned role markers on the new boot.
func (t *target) finishNode(ctx context.Context, o *talos.Observation) error {
	auth, err := talos.KubernetesClientTLS(ctx, t.selection.Kubernetes, 10*time.Minute)
	if err != nil {
		return err
	}
	device, err := network.ClientFromContext(ctx, t.accessFrom)
	if err != nil {
		return err
	}
	if device.Revision() != t.from.Revision {
		return unknown("network changed during worker verification")
	}
	k, err := transport.Open(ctx, device, t.ingress.servers, auth)
	if err != nil {
		return err
	}
	defer k.Close()
	nodes := k.Resource(schema.GroupVersionResource{Version: "v1", Resource: "nodes"})
	n, err := nodes.Get(ctx, t.Machine, meta.GetOptions{})
	if err != nil {
		return unknown("read Node/%s: %v", t.Machine, err)
	}
	boot, _, _ := unstructured.NestedString(n.Object, "status", "nodeInfo", "bootID")
	if boot != o.BootID {
		return unknown("waiting for Node/%s to report the worker boot", t.Machine)
	}
	conditions, _, _ := unstructured.NestedSlice(n.Object, "status", "conditions")
	if !slices.ContainsFunc(conditions, func(x any) bool { c, _ := x.(object); return c["type"] == "Ready" && c["status"] == "True" }) {
		return unknown("waiting for Node/%s to be Ready", t.Machine)
	}
	changed, err := retireRole(n)
	if err != nil || !changed {
		return err
	}
	if err = t.recheck(ctx); err != nil {
		return err
	}
	if _, err = nodes.Update(ctx, n, meta.UpdateOptions{}); err != nil {
		return unknown("update Node/%s role: %v", t.Machine, err)
	}
	return pending("verify worker role on Node/" + t.Machine)
}

func retireRole(n *unstructured.Unstructured) (bool, error) {
	owned := func(annotation, key string) bool {
		var keys []string
		return json.Unmarshal([]byte(n.GetAnnotations()[annotation]), &keys) == nil && slices.Contains(keys, key)
	}
	labels := n.GetLabels()
	changed := false
	for _, key := range []string{constants.LabelNodeRoleControlPlane, constants.LabelExcludeFromExternalLB} {
		if value, ok := labels[key]; ok {
			if value != "" || !owned(constants.AnnotationOwnedLabels, key) {
				if key == constants.LabelNodeRoleControlPlane {
					return false, blocked("unmanaged control-plane label on Node/%s", n.GetName())
				}
				continue
			}
			delete(labels, key)
			changed = true
		}
	}
	if changed {
		n.SetLabels(labels)
	}
	taints, _, err := unstructured.NestedSlice(n.Object, "spec", "taints")
	if err != nil {
		return false, err
	}
	for i, item := range taints {
		taint, _ := item.(object)
		if taint["key"] != constants.LabelNodeRoleControlPlane {
			continue
		}
		if taint["effect"] != "NoSchedule" || text(taint, "value") != "" || !owned(constants.AnnotationOwnedTaints, constants.LabelNodeRoleControlPlane) {
			return false, blocked("unmanaged control-plane taint on Node/%s", n.GetName())
		}
		return true, unstructured.SetNestedSlice(n.Object, slices.Delete(taints, i, i+1), "spec", "taints")
	}
	return changed, nil
}
