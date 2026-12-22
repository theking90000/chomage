package observe

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	corev1 "k8s.io/api/core/v1"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/internal/clients"
)

// FailedNode binds the stale registration to the exact Kubernetes object.
// The resource version is re-read after review, then used as a precondition.
type FailedNode struct {
	Host, UID, UUID, Revision string
}

// ReplacementInventory supplements normal inventory with a check of the
// failed machine's role, private address, condition and remaining workloads.
func ReplacementInventory(ctx context.Context, c instance.Config, pair *Profiles, name string) (Membership, FailedNode, Access, error) {
	var zero FailedNode
	r, err := inventoryReader(c, pair)
	if err != nil {
		return Membership{}, zero, Access{}, err
	}
	defer r.close()
	live, err := membership(ctx, &memberReader{reader: r}, c)
	if err != nil {
		return Membership{}, zero, Access{}, err
	}
	id := live.Nodes[name]
	if id == "" {
		return live, zero, r.Access, nil
	}
	host := c.Machines[name].NodeHostname(name)
	b, err := r.kube(ctx, "/api/v1/nodes/"+host)
	var n node
	if err != nil || !clients.UniqueStream(b) || json.Unmarshal(b, &n) != nil {
		return Membership{}, zero, Access{}, errors.New("cannot verify the failed Node registration")
	}
	meta := n.Metadata
	ip, ok := n.internalIP()
	_, cp := meta.Labels["node-role.kubernetes.io/control-plane"]
	if !ok || ip != c.NodeAddress(name) || !cp || meta.Name != host || !coreapi.UUID(meta.UID) ||
		meta.ResourceVersion == "" || meta.DeletionTimestamp != "" || strings.ToLower(n.Status.NodeInfo.SystemUUID) != id {
		return Membership{}, zero, Access{}, errors.New("verify failed control plane name, hardware UUID, private address and Node ownership")
	}
	down := false
	for _, condition := range n.Status.Conditions {
		if condition.Type == "Ready" {
			if down || (condition.Status != "False" && condition.Status != "Unknown") {
				return Membership{}, zero, Access{}, errors.New("control plane may have returned, verify Node readiness before replacing it")
			}
			down = true
		}
	}
	if !down {
		return Membership{}, zero, Access{}, errors.New("missing Node Ready condition, wait for an explicit failure observation")
	}
	if err := checkWorkloads(ctx, r, host); err != nil {
		return Membership{}, zero, Access{}, err
	}
	return live, FailedNode{host, meta.UID, id, meta.ResourceVersion}, r.Access, nil
}

func checkWorkloads(ctx context.Context, r reader, host string) error {
	pods, ok := list[corev1.Pod](ctx, r, "/api/v1/pods?fieldSelector=spec.nodeName%3D"+host, "v1", "PodList", decodeEvidence)
	if !ok {
		return errors.New("cannot verify remaining workloads on the failed control plane")
	}
	for _, p := range pods {
		if p.Spec.NodeName != host {
			return errMembers
		}
		if p.Status.Phase == corev1.PodSucceeded || p.Status.Phase == corev1.PodFailed || p.Annotations[corev1.MirrorPodAnnotationKey] != "" {
			continue
		}
		daemon := false
		for _, owner := range p.OwnerReferences {
			if owner.Controller != nil && *owner.Controller && owner.Kind == "DaemonSet" && owner.APIVersion == "apps/v1" {
				daemon = true
			}
		}
		if !daemon {
			return errors.New("review data and drain workloads from the failed control plane before replacing it")
		}
	}
	return nil
}
