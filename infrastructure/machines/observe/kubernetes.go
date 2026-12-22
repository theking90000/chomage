package observe

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	appsv1 "k8s.io/api/apps/v1"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

type meta struct {
	Name, UID, ResourceVersion string
	Labels                     map[string]string
	Generation                 int64
	DeletionTimestamp          string
}
type node struct {
	Metadata meta
	Spec     struct{ Unschedulable bool }
	Status   struct {
		Conditions  []struct{ Type, Status string }
		Addresses   []struct{ Type, Address string }
		NodeInfo    struct{ Architecture, SystemUUID, OSImage, KubeletVersion, BootID, OperatingSystem string }
		Allocatable map[string]string
	}
}
type apiList[T any] struct {
	APIVersion, Kind string
	Metadata         struct {
		Continue           string
		RemainingItemCount int
	}
	Items []T
}

func readList[T any](ctx context.Context, r reader, path string) (apiList[T], bool) {
	var result apiList[T]
	b, err := r.kube(ctx, path)
	if err != nil || json.Unmarshal(b, &result) != nil || result.Items == nil || result.Metadata.Continue != "" {
		return apiList[T]{}, false
	}
	return result, true
}

func list[T any](ctx context.Context, r reader, path string) ([]T, bool) {
	items, ok := readList[T](ctx, r, path)
	return items.Items, ok
}

type namespace struct {
	APIVersion, Kind string
	Metadata         meta
	Status           struct{ Phase string }
}

func systemNamespace(ctx context.Context, r reader) (namespace, error) {
	var ns namespace
	b, err := r.kube(ctx, "/api/v1/namespaces/kube-system")
	if err != nil {
		return ns, err
	}
	if json.Unmarshal(b, &ns) != nil || ns.Metadata.Name != "kube-system" || !intent.UUID(ns.Metadata.UID) {
		return ns, errShape
	}
	return ns, nil
}

func kubeVersion(ctx context.Context, r reader) string {
	var v struct{ GitVersion string }
	b, err := r.kube(ctx, "/version")
	if err == nil && json.Unmarshal(b, &v) == nil && intent.Version(v.GitVersion) {
		return v.GitVersion
	}
	return ""
}

func observeFlux(ctx context.Context, r reader) reconcile.Flux {
	var f reconcile.Flux
	deployments, ok := list[appsv1.Deployment](ctx, r, "/apis/apps/v1/namespaces/flux-system/deployments")
	if !ok {
		return f
	}
	for i := range deployments {
		d := &deployments[i]
		n := d.Name
		if n != "source-controller" && n != "kustomize-controller" && n != "helm-controller" {
			continue
		}
		version := d.Labels["app.kubernetes.io/version"]
		if !intent.Version(version) || f.Version != "" && f.Version != version {
			return reconcile.Flux{}
		}
		f.Version = version
		ready, _ := kubernetes.DeploymentRollout(d)
		switch n {
		case "source-controller":
			f.SourceReady = ready
		case "kustomize-controller":
			f.KustomizeReady = ready
		case "helm-controller":
			f.HelmReady = ready
		}
	}
	sources, ok := list[struct{}](ctx, r, "/apis/source.toolkit.fluxcd.io/v1/gitrepositories")
	if !ok {
		return f
	}
	ks, ok := list[struct{}](ctx, r, "/apis/kustomize.toolkit.fluxcd.io/v1/kustomizations")
	if !ok {
		return f
	}
	f.Observed = true
	f.Sources = len(sources)
	f.Reconcilers = len(ks)
	return f
}

func (n node) ready(role string) bool {
	ready := n.readiness(role)
	return ready != nil && *ready
}

func (n node) readiness(role string) *bool {
	if n.Metadata.DeletionTimestamp != "" || n.Spec.Unschedulable {
		return new(false)
	}
	_, cp := n.Metadata.Labels["node-role.kubernetes.io/control-plane"]
	if cp != (role == "controlplane") {
		return new(false)
	}
	conditions := map[string]string{}
	for _, c := range n.Status.Conditions {
		if _, duplicate := conditions[c.Type]; duplicate {
			return nil
		}
		conditions[c.Type] = c.Status
	}
	if conditions["Ready"] == "False" {
		return new(false)
	}
	known := conditions["Ready"] == "True"
	for _, name := range []string{"MemoryPressure", "PIDPressure", "DiskPressure", "NetworkUnavailable"} {
		status, present := conditions[name]
		if !present && name == "NetworkUnavailable" {
			continue
		}
		if status == "True" {
			return new(false)
		}
		known = known && status == "False"
	}
	if !known {
		return nil
	}
	return new(true)
}

func (n node) internalIP() (string, bool) {
	var ip string
	count := 0
	for _, addr := range n.Status.Addresses {
		if addr.Type == "InternalIP" {
			count++
			ip = addr.Address
		}
	}
	return ip, count == 1
}

// Discovery returns only normalized evidence and static, non-sensitive diagnostics.
type Discovery struct {
	ControlPlaneMemory map[string]map[string]string // Machine name, then static pod component
	State              reconcile.State
	Issues             []reconcile.Finding
}

func (d *Discovery) warn(n, reason string) {
	d.Issues = append(d.Issues, reconcile.Finding{Target: n, Code: "observation", Reason: reason})
}

func (a Access) Live(ctx context.Context, c intent.Config) (Discovery, error) {
	if err := a.Recheck(c); err != nil {
		return Discovery{}, err
	}
	r := a.reader()
	defer r.close()
	return discover(ctx, r, c), nil
}

func discover(ctx context.Context, r reader, c intent.Config) Discovery {
	d := Discovery{State: reconcile.State{Machines: map[string]reconcile.Machine{}}}
	s := &d.State
	health := map[string]bool{}
	talosNames := map[string]string{}
	var leaderIP string
	expected := map[string]string{}
	record := func(name string, t talosNode, issue string) {
		m := c.Machines[name]
		s.Machines[name] = t.machine
		if issue != "" {
			d.warn(name, issue)
			return
		}
		talosNames[name] = t.name
		if m.Role == "controlplane" && t.machine.Role == "controlplane" {
			health[t.name] = t.etcdHealthy
			if c.Tunnel != nil {
				expected[t.name] = c.NodeAddress(name)
			}
			if leaderIP == "" || t.etcdHealthy {
				leaderIP = c.NodeAddress(name)
			}
		}
	}
	names := c.Names()
	if c.Tunnel != nil {
		// Verify the hub endpoint before using its Talos proxy.
		hub := c.Tunnel.Hub
		t, issue := probeTalos(ctx, r, c, hub)
		record(hub, t, issue)
		names = slices.DeleteFunc(names, func(n string) bool { return n == hub })
		if leaderIP == "" {
			for _, name := range names {
				d.warn(name, "no verified Talos proxy for this tunnel")
			}
			names = nil
		}
	}
	type probe struct {
		node  talosNode
		issue string
	}
	probes := ReadMachines(names, func(name string) probe {
		t, issue := probeTalos(ctx, r, c, name)
		return probe{t, issue}
	})
	for i, name := range names {
		record(name, probes[i].node, probes[i].issue)
	}
	if leaderIP == "" {
		d.warn("cluster", "no authenticated and verified Talos control plane")
		return d
	}
	var ids map[string]uint64
	var err error
	if planes := c.ControlPlanes(); len(planes) > 1 {
		rosters := ReadMachines(planes, func(name string) map[string]uint64 {
			if talosNames[name] == "" {
				return nil
			}
			local, e := memberVoters(ctx, r, c, name, talosNames[name], "")
			if e != nil {
				return nil
			}
			return local
		})
		for _, local := range rosters {
			if local == nil || ids != nil && !maps.Equal(ids, local) {
				err = errMembers
				break
			}
			ids = local
		}
	} else {
		ids, err = voterIDs(ctx, r, leaderIP, expected, "")
	}
	if err != nil {
		d.warn("etcd", "cannot verify the same voting identities on every control plane")
	} else {
		s.Voters = len(ids)
		for host := range ids {
			if health[host] {
				s.HealthyVoters++
			}
		}
	}
	ns, nsErr := systemNamespace(ctx, r)
	if nsErr != nil {
		d.warn("cluster", "cannot verify kube-system identity")
		return d
	}
	s.SystemUID = ns.Metadata.UID
	if s.SystemUID != c.Cluster.Trust.SystemUID {
		return d
	}
	s.Kubernetes = kubeVersion(ctx, r)
	inventory, ok := readList[node](ctx, r, "/api/v1/nodes")
	if !ok || inventory.Metadata.RemainingItemCount != 0 {
		d.warn("cluster", "incomplete node list")
		return d
	}
	pods, podsOK := list[pod](ctx, r, "/api/v1/pods")
	if !podsOK {
		d.warn("cluster", "memory requests unavailable")
	}
	d.matchNodes(c, talosNames, inventory.Items, pods, podsOK)
	s.Flux = observeFlux(ctx, r)
	return d
}

func (d *Discovery) matchNodes(c intent.Config, talosNames map[string]string, nodes []node, pods []pod, podsOK bool) {
	s := &d.State
	matched := map[string]bool{}
	d.ControlPlaneMemory = make(map[string]map[string]string)
	for _, n := range nodes {
		id := strings.ToLower(n.Status.NodeInfo.SystemUUID)
		name := ""
		for key, m := range c.Machines {
			if m.Identity.UUID == id {
				name = key
				break
			}
		}
		if name == "" {
			if !intent.Name(n.Metadata.Name) || !intent.UUID(id) {
				d.warn("cluster", "node without a verifiable identity")
				continue
			}
			external := n.Metadata.Name
			if _, exists := s.Machines[external]; exists {
				d.warn("cluster", "conflicting name for an unknown UUID")
				continue
			}
			s.Machines[external] = reconcile.Machine{Phase: reconcile.Installed, Identity: intent.Identity{UUID: id}}
			continue
		}
		a := s.Machines[name]
		if a.Phase != reconcile.Installed {
			continue
		}
		expected := c.Machines[name].Hostname
		if matched[name] || n.Metadata.Name != talosNames[name] || n.Status.NodeInfo.Architecture != c.Machines[name].Arch ||
			(expected != "" && (expected != n.Metadata.Name || n.Metadata.Labels["kubernetes.io/hostname"] != expected || n.Metadata.Labels["kubernetes.io/arch"] != c.Machines[name].Arch)) {
			a.Phase = reconcile.Mismatch
			s.Machines[name] = a
			continue
		}
		if a.Tunnel != nil {
			ip, unique := n.internalIP()
			a.Tunnel.InternalIP = ip
			if !unique || ip != c.NodeAddress(name) {
				a.Phase = reconcile.Mismatch
				s.Machines[name] = a
				d.warn(name, "Kubernetes InternalIP does not match the tunnel assignment")
				continue
			}
		}
		matched[name] = true
		a.Arch = n.Status.NodeInfo.Architecture
		a.Ready = n.readiness(a.Role)
		if podsOK {
			var err error
			a.Memory, err = capacity(n, pods)
			if err != nil {
				d.warn(name, "unknown memory capacity")
			}
			if a.Role == "controlplane" {
				d.controlPlaneRequests(name, n.Metadata.Name, pods)
			}
		}
		s.Machines[name] = a
	}
	for name := range talosNames {
		if !matched[name] {
			a := s.Machines[name]
			if a.Phase == reconcile.Installed {
				a.Phase = reconcile.Partial
				s.Machines[name] = a
			}
			d.warn(name, "no Kubernetes node corroborates the Talos identity")
		}
	}
}
