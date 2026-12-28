package talos

import (
	"context"
	"fmt"

	"github.com/cosi-project/runtime/pkg/resource"
	"github.com/cosi-project/runtime/pkg/safe"
	"github.com/siderolabs/talos/pkg/machinery/resources/k8s"
)

// KubernetesHealth checks the local API load balancer and, on a control
// plane, the kubelet's own static pod observations. It needs no API client.
func (c *Client) KubernetesHealth(ctx context.Context, controlPlane bool) error {
	st := c.api.State()
	prism, err := safe.StateGetByID[*k8s.KubePrismStatuses](ctx, st, k8s.KubePrismStatusesID)
	if err != nil || prism.Metadata().Phase() != resource.PhaseRunning || !prism.TypedSpec().Healthy ||
		prism.TypedSpec().Host != "127.0.0.1:7445" {
		return readError("KubePrism readiness on 127.0.0.1:7445", err)
	}
	if !controlPlane {
		return nil
	}
	node, err := safe.StateGetByID[*k8s.Nodename](ctx, st, k8s.NodenameID)
	if err != nil || node.Metadata().Phase() != resource.PhaseRunning || node.TypedSpec().Nodename == "" {
		return readError("Kubernetes node name", err)
	}
	for _, component := range []string{k8s.APIServerID, k8s.ControllerManagerID, k8s.SchedulerID} {
		id := "kube-system/" + component + "-" + node.TypedSpec().Nodename
		pod, err := safe.StateGetByID[*k8s.StaticPodStatus](ctx, st, id)
		if err != nil || pod.Metadata().Phase() != resource.PhaseRunning {
			return readError(component+" static pod", err)
		}
		status := pod.TypedSpec().PodStatus
		conditions, _ := status["conditions"].([]any)
		ready := false
		for _, raw := range conditions {
			condition, _ := raw.(map[string]any)
			if condition["type"] == "Ready" {
				ready = condition["status"] == "True"
			}
		}
		if !ready || status["phase"] != "Running" {
			return fmt.Errorf("%s static pod is not ready", component)
		}
	}
	return nil
}
