package commission

import (
	"fmt"
	"strings"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/versions"
)

type metadata struct {
	Name, UID, DeletionTimestamp string
	Labels                       map[string]string
}

func (s *session) systemUID() (string, error) {
	raw, err := s.kube("/api/v1/namespaces/kube-system")
	if err != nil {
		return "", err
	}
	var ns struct {
		APIVersion, Kind string
		Metadata         metadata
		Status           struct{ Phase string }
	}
	if !decode(raw, &ns) || ns.APIVersion != "v1" || ns.Kind != "Namespace" ||
		ns.Metadata.Name != "kube-system" || !coreapi.UUID(ns.Metadata.UID) ||
		ns.Metadata.DeletionTimestamp != "" || ns.Status.Phase != "Active" {
		return "", fmt.Errorf("%w, kube-system namespace", ErrEvidence)
	}
	return ns.Metadata.UID, nil
}

func (s *session) kubernetesIdentity(boot string) (string, error) {
	raw, err := s.kube("/readyz")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(string(raw)) != "ok" {
		return "", fmt.Errorf("%w, Kubernetes API readiness", ErrPending)
	}
	raw, err = s.kube("/version")
	if err != nil {
		return "", err
	}
	var version struct{ GitVersion string }
	if !decode(raw, &version) || version.GitVersion != versions.Kubernetes {
		return "", fmt.Errorf("%w, Kubernetes release", ErrIdentity)
	}
	uid, err := s.systemUID()
	if err != nil {
		return "", err
	}
	raw, err = s.kube("/api/v1/nodes")
	if err != nil {
		return "", err
	}
	var nodes struct {
		APIVersion, Kind string
		Metadata         struct {
			Continue           string
			RemainingItemCount int
		}
		Items []node
	}
	if !decode(raw, &nodes) || nodes.APIVersion != "v1" || nodes.Kind != "NodeList" || nodes.Items == nil ||
		nodes.Metadata.Continue != "" || nodes.Metadata.RemainingItemCount != 0 || len(nodes.Items) > 1 {
		return "", fmt.Errorf("%w, expected an unpaginated single node", ErrEvidence)
	}
	if len(nodes.Items) == 0 {
		return "", fmt.Errorf("%w, node registration", ErrPending)
	}
	if err = nodes.Items[0].verify(s.m, boot); err != nil {
		return "", err
	}
	again, err := s.systemUID()
	if err != nil {
		return "", err
	}
	if uid != again {
		return "", fmt.Errorf("%w, kube-system UID changed", ErrIdentity)
	}
	return uid, nil
}

type node struct {
	Metadata metadata
	Spec     struct {
		Unschedulable bool
		Taints        []struct{ Key, Value, Effect string }
	}
	Status struct {
		Conditions []struct{ Type, Status string }
		Addresses  []struct{ Type, Address string }
		NodeInfo   struct{ Architecture, SystemUUID, BootID, KubeletVersion, OperatingSystem string }
	}
}

func (n node) verify(m enrollment, boot string) error {
	const role = "node-role.kubernetes.io/control-plane"
	meta, info := n.Metadata, n.Status.NodeInfo
	if meta.Name != m.Hostname || !coreapi.UUID(meta.UID) || meta.DeletionTimestamp != "" ||
		meta.Labels["kubernetes.io/hostname"] != m.Hostname || meta.Labels["kubernetes.io/arch"] != m.Arch ||
		info.Architecture != m.Arch || info.OperatingSystem != "linux" || info.KubeletVersion != versions.Kubernetes ||
		strings.ToLower(info.SystemUUID) != m.Identity.UUID || info.BootID != boot {
		return fmt.Errorf("%w, Kubernetes node or boot", ErrIdentity)
	}
	ips := 0
	for _, addr := range n.Status.Addresses {
		if addr.Type == "InternalIP" {
			if addr.Address != m.nodeIP {
				return fmt.Errorf("%w, Kubernetes node IP", ErrIdentity)
			}
			ips++
		}
	}
	if ips != 1 {
		return ErrEvidence
	}
	if _, ok := meta.Labels[role]; !ok {
		return fmt.Errorf("%w, control plane registration", ErrPending)
	}
	taints := 0
	for _, t := range n.Spec.Taints {
		if t.Key == role && t.Value == "" && t.Effect == "NoSchedule" {
			taints++
		}
	}
	if taints != 1 {
		return fmt.Errorf("%w, control plane taint", ErrEvidence)
	}
	seen := map[string]string{}
	for _, c := range n.Status.Conditions {
		if _, ok := seen[c.Type]; ok || c.Type == "" || c.Status == "" {
			return ErrEvidence
		}
		seen[c.Type] = c.Status
	}
	if seen["Ready"] != "True" || seen["MemoryPressure"] != "False" || seen["DiskPressure"] != "False" ||
		seen["PIDPressure"] != "False" || (seen["NetworkUnavailable"] != "" && seen["NetworkUnavailable"] != "False") {
		return fmt.Errorf("%w, Kubernetes node health", ErrPending)
	}
	if n.Spec.Unschedulable {
		return fmt.Errorf("%w, Kubernetes node %s is cordoned. Finish maintenance and restore scheduling", ErrPending, m.Hostname)
	}
	return nil
}
