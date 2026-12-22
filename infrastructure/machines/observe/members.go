package observe

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
)

var (
	// ErrJoinPending permits another read of CheckMembers or Joined. It
	// never authorizes an installation, configuration change or bootstrap.
	ErrJoinPending = errors.New("waiting for the approved member or peer update")
	errMembers     = errors.New("cluster membership or health differs from the enrolled platform")
)

// HostNetwork binds a public observation to the verified Talos and
// Kubernetes boot. Prepared is a retained peer, never an install decision.
type HostNetwork struct {
	Boot, Prepared string
	Evidence       *reconcile.TunnelEvidence
}

// ExistingNetworks verifies registered members before enrollment. Only
// supported network drift may remain. Flux need not yet be installed.
func (a Access) ExistingNetworks(ctx context.Context, current instance.Config, declared *networkplan.ResolvedNetwork) (map[string]HostNetwork, error) {
	m, err := reconcile.NewMembers(current, nil)
	if err != nil || declared == nil {
		return nil, errMembers
	}
	networks := map[string]HostNetwork{}
	_, err = a.checkMembership(ctx, current, memberCheck{members: m, declared: declared, networks: networks})
	if err != nil {
		return nil, err
	}
	return networks, nil
}

// CheckMembers verifies the current cluster membership without requiring Flux.
// For a prepared or installing member, extended marks the existing machines
// that must already have the new peer set. The joining member is never read.
func (a Access) CheckMembers(ctx context.Context, c instance.Config, extended map[string]bool) error {
	m, err := reconcile.NewMembers(c, extended)
	if err != nil {
		return err
	}
	_, err = a.checkMembership(ctx, m.Current(), memberCheck{members: m})
	return err
}

// Joined returns the installed member's boot ID only after the entire new
// membership is healthy. Validate the member projection and open Access against
// the prior membership. The caller must compare the earlier Debian boot.
func (a Access) Joined(ctx context.Context, c instance.Config) (string, error) {
	if c.Cluster.Trust.Pending != instance.Installing {
		return "", errMembers
	}
	prior, desired, err := c.JoinNetworks()
	if err != nil {
		return "", errMembers
	}
	m, err := reconcile.NewMembers(desired, nil)
	if err != nil {
		return "", err
	}
	return a.checkMembership(ctx, prior, memberCheck{members: m, joining: c.Cluster.Trust.Joining})
}

type memberCheck struct {
	members  reconcile.Members
	joining  string
	declared *networkplan.ResolvedNetwork
	networks map[string]HostNetwork
}

func (a Access) checkMembership(ctx context.Context, prior instance.Config, check memberCheck) (string, error) {
	if err := a.Recheck(prior); err != nil {
		return "", err
	}
	r := a.reader()
	defer r.close()
	boot, err := check.observe(ctx, r)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if e := a.Recheck(prior); e != nil {
		return "", e
	}
	return boot, err
}

func (check memberCheck) observe(ctx context.Context, source reader) (string, error) {
	r := &memberReader{reader: source}
	c := check.members.Current()
	hub := c.Tunnel.Hub
	d := Discovery{State: reconcile.State{Machines: map[string]reconcile.Machine{}}}
	s := &d.State
	hosts, boots := map[string]string{}, map[string]string{}
	pendingNetwork := false
	var voters map[string]uint64
	probe := func(name string, registered node) error {
		t, boot, err := check.probe(ctx, r, name, registered)
		if err != nil {
			return fmt.Errorf("%s, %w", name, err)
		}
		if t.machine.Role == "controlplane" {
			ids, err := memberVoters(ctx, r, c, name, t.name, check.joining)
			if err != nil {
				return fmt.Errorf("%s, cannot verify local etcd ID and voting membership, %w", name, err)
			}
			if voters != nil && !maps.Equal(voters, ids) {
				return fmt.Errorf("%w, control planes disagree on etcd identities", errMembers)
			}
			voters = ids
			s.Voters = len(voters)
			s.HealthyVoters++ // probe required a healthy local etcd service and volume
		}
		s.Machines[name], hosts[name], boots[name] = t.machine, t.name, boot
		if t.previousPeers || t.previousRoutes {
			pendingNetwork = true
		}
		if t.previousPeers {
			check.members = check.members.Previous(name)
		}
		return nil
	}
	// Establish the hub and exact voter list before trusting the proxy.
	if err := probe(hub, node{}); err != nil {
		return "", err
	}
	ns, nsErr := systemNamespace(ctx, r)
	if nsErr != nil || !activeSystem(ns, c) {
		return "", fmt.Errorf("%w, kube-system", errMembers)
	}
	s.SystemUID = ns.Metadata.UID
	s.Kubernetes = kubeVersion(ctx, r)
	ready, err := r.kube(ctx, "/readyz")
	if s.Kubernetes != c.Cluster.Kubernetes || err != nil || strings.TrimSpace(string(ready)) != "ok" {
		return "", fmt.Errorf("%w, Kubernetes API", errMembers)
	}
	nodes, err := check.nodes(ctx, r, boots, hosts)
	if err != nil {
		return "", err
	}
	for _, name := range c.Names() {
		if name != hub && name != check.joining {
			if err := probe(name, nodes[name]); err != nil {
				return "", err
			}
		}
	}
	if check.joining != "" {
		if err := probe(check.joining, nodes[check.joining]); err != nil {
			return "", err
		}
	}
	// Corroborate every Talos boot with Kubernetes after the proxy reads.
	// Refuse a replaced Node, a changed boot or an unexpected registration.
	if len(c.Machines) > 1 {
		again, err := check.nodes(ctx, r, boots, hosts)
		if err != nil {
			return "", err
		}
		for name, n := range nodes {
			if again[name].Metadata.UID != n.Metadata.UID {
				return "", fmt.Errorf("%w, Kubernetes node changed", errMembers)
			}
		}
		nodes = again
	}
	if check.joining != "" && !nodes[check.joining].ready(c.Machines[check.joining].Role) {
		return "", ErrJoinPending
	}
	pods, ok := podList(ctx, r)
	if !ok {
		return "", fmt.Errorf("%w, pod inventory", errMembers)
	}
	ordered := make([]node, 0, len(nodes))
	for _, name := range c.Names() {
		ordered = append(ordered, nodes[name])
	}
	d.matchNodes(c, hosts, ordered, pods, true)
	plan := check.members.Compare(*s)
	if len(plan.Blockers) != 0 {
		b := plan.Blockers[0]
		return "", fmt.Errorf("%w, %s, %s", errMembers, b.Target, b.Reason)
	}
	if check.networks != nil {
		for _, change := range plan.Changes {
			if change.Code != "wireguard" {
				return "", errMembers
			}
		}
		for name, a := range s.Machines {
			network := check.networks[name]
			network.Boot, network.Evidence = boots[name], a.Tunnel
			check.networks[name] = network
		}
	}
	if len(d.Issues) != 0 || check.networks == nil && !plan.Converged() {
		return "", errMembers
	}
	if ns, err := systemNamespace(ctx, r); err != nil || !activeSystem(ns, c) {
		return "", fmt.Errorf("%w, kube-system changed", errMembers)
	}
	if name := check.joining; name != "" {
		again, err := memberBoot(ctx, r, c.NodeAddress(name))
		if err != nil {
			return "", joiningError(err)
		}
		if again != boots[name] {
			return "", fmt.Errorf("%w, member boot changed", errMembers)
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if pendingNetwork {
		return "", ErrJoinPending
	}
	return boots[check.joining], nil
}

func activeSystem(ns namespace, c instance.Config) bool {
	return ns.APIVersion == "v1" && ns.Kind == "Namespace" && ns.Metadata.DeletionTimestamp == "" &&
		ns.Status.Phase == "Active" && ns.Metadata.UID == c.Cluster.Trust.SystemUID
}

func (check memberCheck) nodes(ctx context.Context, r reader, boots, hosts map[string]string) (map[string]node, error) {
	c := check.members.Current()
	items, ok := nodeList(ctx, r)
	if !ok {
		return nil, fmt.Errorf("%w, incomplete node list", errMembers)
	}
	want := make(map[string]string, len(c.Machines))
	for name, m := range c.Machines {
		want[m.Identity.UUID] = name
	}
	found := map[string]node{}
	waitingForRole := false
	uids, names := map[string]bool{}, map[string]bool{}
	for _, n := range items {
		meta, info := n.Metadata, n.Status.NodeInfo
		name := want[strings.ToLower(info.SystemUUID)]
		m := c.Machines[name]
		_, cp := meta.Labels["node-role.kubernetes.io/control-plane"]
		ip, unique := n.internalIP()
		if name == "" || found[name].Metadata.UID != "" || !coreapi.UUID(meta.UID) || uids[meta.UID] ||
			!coreapi.Name(meta.Name) || names[meta.Name] || meta.DeletionTimestamp != "" ||
			m.Hostname != "" && meta.Name != m.Hostname || hosts[name] != "" && meta.Name != hosts[name] ||
			meta.Labels["kubernetes.io/hostname"] != meta.Name || meta.Labels["kubernetes.io/arch"] != m.Arch ||
			info.Architecture != m.Arch || info.OperatingSystem != "linux" || info.KubeletVersion != c.Cluster.Kubernetes ||
			!coreapi.UUID(info.BootID) || boots[name] != "" && info.BootID != boots[name] ||
			!unique || ip != c.NodeAddress(name) {
			return nil, fmt.Errorf("%w, Kubernetes node identity", errMembers)
		}
		// Talos applies the control-plane label after kubelet registers the Node.
		// Only its absence on the approved joining control plane can be transient.
		if cp != (m.Role == "controlplane") {
			if name != check.joining || cp {
				return nil, fmt.Errorf("%w, %s Kubernetes node role", errMembers, name)
			}
			waitingForRole = true
		}
		conditions := map[string]bool{}
		for _, condition := range n.Status.Conditions {
			if condition.Type == "" || condition.Status == "" || conditions[condition.Type] {
				return nil, fmt.Errorf("%w, ambiguous node conditions", errMembers)
			}
			conditions[condition.Type] = true
		}
		if name != check.joining && !n.ready(m.Role) {
			return nil, fmt.Errorf("%w, unhealthy existing member %s", errMembers, name)
		}
		names[meta.Name], uids[meta.UID], found[name] = true, true, n
	}
	for name := range c.Machines {
		if name != check.joining && found[name].Metadata.UID == "" {
			return nil, fmt.Errorf("%w, missing existing member", errMembers)
		}
	}
	if waitingForRole {
		return nil, fmt.Errorf("%s, Kubernetes control-plane label not yet present, %w", check.joining, ErrJoinPending)
	}
	return found, nil
}
