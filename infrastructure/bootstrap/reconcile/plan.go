// Package reconcile compares evidence to intent without performing any I/O.
package reconcile

import (
	"fmt"
	"maps"
	"slices"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/networking"
)

type Phase string

const (
	Absent      Phase = "absent" // positively attested, never inferred from timeouts
	Unreachable Phase = "unreachable"
	Debian      Phase = "debian"
	Maintenance Phase = "maintenance"
	Installed   Phase = "talos"
	Partial     Phase = "partial"
	Repair      Phase = "repair"
	Foreign     Phase = "foreign"
	Mismatch    Phase = "identity-mismatch"
)

type Machine struct {
	Phase    Phase            `json:"phase"`
	Identity coreapi.Identity `json:"identity"`
	Arch     string           `json:"arch"`
	Firmware string           `json:"firmware"`
	Talos    string           `json:"talos"`
	Role     string           `json:"role"`
	Ready    *bool            `json:"ready"`   // Kubernetes node, nil without a conclusive observation
	Healthy  *bool            `json:"healthy"` // Talos machine status
	Cordoned bool             `json:"cordoned,omitempty"`
	Memory   *Capacity        `json:"memory,omitempty"`
	Tunnel   *TunnelEvidence  `json:"tunnel,omitempty"`
}

// TunnelEvidence is set after checking the kernel interface, peers and routes.
// Each recovery endpoint records a verified operator identity. Never retain its endpoint.
// The separate InternalIP comes from Kubernetes.
type TunnelEvidence struct {
	Additional      bool                  `json:"-"`
	AdditionalDrift bool                  `json:"-"`
	Previous        *networking.WireGuard `json:"-"`
	Address         string                `json:"address"`
	PublicKey       string                `json:"publicKey"`
	ListenPort      uint16                `json:"listenPort"`
	PeerCount       int                   `json:"peerCount"`
	InternalIP      string                `json:"internalIP"`
	OperatorKey     string                `json:"operatorKey,omitempty"`
	OperatorAddress string                `json:"operatorAddress,omitempty"`
}

func matchesTunnel(c instance.Config, name string, observed *TunnelEvidence) bool {
	if c.Tunnel == nil {
		return observed == nil
	}
	peer := c.Tunnel.Peers[name]
	plan, err := networking.Plan(c.Tunnel, name)
	if err != nil || observed == nil {
		return false
	}
	if observed.Previous != nil {
		plan = *observed.Previous
	}
	var operatorKey, operatorAddress string
	if op := c.Tunnel.Operator; c.Tunnel.RecoveryEndpoint(name) {
		operatorKey, operatorAddress = op.PublicKey, op.Address
	}
	return observed.Address == peer.Address && observed.InternalIP == peer.Address &&
		observed.OperatorKey == operatorKey && observed.OperatorAddress == operatorAddress &&
		observed.PublicKey == peer.PublicKey && observed.ListenPort == plan.ListenPort && observed.PeerCount == len(plan.Peers)
}

type Capacity struct {
	AllocatableMiB int64 `json:"allocatableMiB"`
	RequestedMiB   int64 `json:"requestedMiB"`
}

type Flux struct {
	Observed       bool   `json:"observed"`
	Version        string `json:"version,omitempty"`
	HelmReady      bool   `json:"helmReady,omitempty"`
	SourceReady    bool   `json:"sourceReady"`
	KustomizeReady bool   `json:"kustomizeReady"`
	Sources        int    `json:"sources"`
	Reconcilers    int    `json:"reconcilers"`
}

type State struct {
	Machines      map[string]Machine `json:"machines"`
	SystemUID     string             `json:"systemUID"`
	Kubernetes    string             `json:"kubernetes"`
	Voters        int                `json:"voters"`
	HealthyVoters int                `json:"healthyVoters"`
	Flux          Flux               `json:"flux"`
}

type Finding struct {
	Target string `json:"target"`
	Code   string `json:"code"`
	Reason string `json:"reason"`
}

type Plan struct {
	Blockers []Finding `json:"blockers"`
	Changes  []Finding `json:"changes"`
}

func (p Plan) Converged() bool             { return len(p.Blockers) == 0 && len(p.Changes) == 0 }
func (p *Plan) Block(t, code, why string)  { p.Blockers = append(p.Blockers, Finding{t, code, why}) }
func (p *Plan) Change(t, code, why string) { p.Changes = append(p.Changes, Finding{t, code, why}) }

// AllowsFlux checks the platform before installing or repairing Flux.
// Flux itself may be absent or unhealthy. Every other finding blocks work.
func (p Plan) AllowsFlux(c instance.Config, state State) bool {
	if state.SystemUID == "" || state.SystemUID != c.Cluster.Trust.SystemUID || len(state.Machines) != len(c.Machines) ||
		state.Flux.Version != "" && state.Flux.Version != c.Cluster.Flux {
		return false
	}
	for name := range c.Machines {
		if state.Machines[name].Phase != Installed {
			return false
		}
	}
	for _, findings := range [][]Finding{p.Blockers, p.Changes} {
		for _, f := range findings {
			if f.Target != "flux" || f.Code != "unknown" && f.Code != "repair-flux" {
				return false
			}
		}
	}
	return true
}

// SafeToStop checks the current voting set before an interruption.
// A membership change needs an additional check of the resulting set.
func SafeToStop(voters, healthy int, stoppingHealthy bool) bool {
	if voters < 1 || healthy < 0 || healthy > voters {
		return false
	}
	if stoppingHealthy {
		healthy--
	}
	return healthy >= voters/2+1
}

// Retirement checks both the former name and the hardware identity. Only
// a complete authenticated membership list can establish absence.
func Retirement(retired map[string]string, name, uuid string) *Finding {
	if id, ok := retired[name]; ok && id != uuid {
		return &Finding{name, "identity-mismatch", "retired name has a different identity, verify the node and retain all data"}
	}
	for former, id := range retired {
		if id == uuid {
			return &Finding{former, "retired", "retired identity still present, verify data, drain, membership and quorum before proceeding"}
		}
	}
	return nil
}

func Compare(c instance.Config, s State) Plan {
	return compare(c, s, nil)
}

func compare(c instance.Config, s State, members *Members) Plan {
	p := Plan{Blockers: []Finding{}, Changes: []Finding{}}
	if err := c.Validate(); err != nil {
		p.Block("instance", "invalid", err.Error())
		return p
	}
	if s.SystemUID != "" && s.SystemUID != c.Cluster.Trust.SystemUID {
		p.Block("cluster", "foreign", "kube-system UID mismatch, refusing intervention")
		return p
	}
	for _, n := range c.Names() {
		a, ok := s.Machines[n]
		if !ok {
			p.Block(n, "unknown", "no verifiable observation, keep the machine")
			continue
		}
		p.machine(n, c.Machines[n], a, c.Cluster.Talos)
		want := c
		if members != nil {
			want = members.Expected(n)
		}
		if a.Phase == Installed && !matchesTunnel(want, n, a.Tunnel) {
			p.Block(n, "tunnel", "unverified WireGuard identity, membership or Kubernetes node address")
		} else if a.Tunnel != nil && (a.Tunnel.Previous != nil || a.Tunnel.AdditionalDrift) {
			p.Change(n, "wireguard", "Reconcile WireGuard peers and host routes")
		}
	}
	for _, n := range slices.Sorted(maps.Keys(s.Machines)) {
		if _, active := c.Machines[n]; active {
			continue
		}
		observed := s.Machines[n]
		if !coreapi.Name(n) {
			p.Block("cluster", "unknown", "unidentified machine")
			continue
		}
		if id, retired := c.Retired[n]; retired {
			if observed.Phase == Absent && (observed.Identity.UUID == "" || observed.Identity.UUID == id) {
				continue
			}
			if observed.Phase == Unreachable || observed.Identity.UUID == "" {
				p.Block(n, "unknown", "cannot verify retired identity, inspect cluster membership")
				continue
			}
		}
		if finding := Retirement(c.Retired, n, observed.Identity.UUID); finding != nil {
			p.Blockers = append(p.Blockers, *finding)
		} else {
			p.Block(n, "orphan", "machine outside inventory, retain data and verify identity")
		}
	}
	if s.SystemUID == "" {
		p.Block("cluster", "unknown", "Kubernetes identity unknown, never reinitialize etcd")
		return p
	}
	if !SafeToStop(s.Voters, s.HealthyVoters, false) {
		p.Block("etcd", "quorum", "quorum unproven, membership changes blocked")
	}
	if s.Voters != len(c.ControlPlanes()) {
		p.Block("etcd", "membership", "voter count differs from desired control plane count")
	}
	if s.Kubernetes == "" {
		p.Block("cluster", "unknown", "Kubernetes version unavailable")
	} else if s.Kubernetes != c.Cluster.Kubernetes {
		p.Change("cluster", "kubernetes-version", "plan a Kubernetes migration")
	}
	if members != nil {
		return p
	}
	switch {
	case !s.Flux.Observed:
		p.Block("flux", "unknown", "incomplete controller observation")
	case !s.Flux.SourceReady || !s.Flux.KustomizeReady:
		p.Change("flux", "repair-flux", "source or kustomize controller missing or unavailable")
	case len(c.Applications) != 0 && !s.Flux.HelmReady:
		p.Change("flux", "repair-flux", "Helm controller missing or unavailable")
	case s.Flux.Version == "":
		p.Block("flux", "unknown", "controller version unknown")
	case s.Flux.Version != c.Cluster.Flux:
		p.Change("flux", "flux-version", "unexpected Flux version")
	}
	return p
}

func (p *Plan) machine(n string, m coreapi.Machine, a Machine, talos string) {
	switch a.Phase {
	case Absent:
		p.Block(n, "absent", "absence confirmed, provide a verified target")
		return
	case Unreachable:
		p.Block(n, "unreachable", "target unreachable, retain inventory and data")
		return
	case Foreign:
		p.Block(n, "foreign", "foreign cluster, no intervention")
		return
	case Mismatch:
		p.Block(n, "identity-mismatch", "identity mismatch, no intervention")
		return
	case Partial:
		p.Block(n, "partial", "incomplete installation or observation, inspect the current stage")
		return
	case Debian, Maintenance, Installed, Repair:
	default:
		p.Block(n, "unknown", "unrecognized state")
		return
	}
	if a.Identity != m.Identity || a.Arch != m.Arch || a.Firmware != m.Firmware {
		p.Block(n, "identity-mismatch", "unexpected UUID, MAC, architecture, boot mode or disk")
		return
	}
	switch a.Phase {
	case Debian:
		p.Change(n, "prepare", "verified Debian host, prepare temporary boot after approval")
	case Maintenance:
		p.Change(n, "install", "Unexpected maintenance mode, verify the installed disk and boot identity before recovery")
	case Repair:
		p.Change(n, "repair", "investigate repair without reinitializing")
	case Installed:
		if a.Role != m.Role {
			p.Block(n, "role", "role mismatch, check topology before intervention")
		}
		if a.Healthy == nil || a.Ready == nil {
			p.Block(n, "unknown", "cannot verify Talos health and Kubernetes node readiness")
		} else if !*a.Healthy || !*a.Ready {
			p.Block(n, "unhealthy", "check Talos and node conditions, no implicit reboot")
		}
		if a.Cordoned {
			p.Block(n, "cordoned", "Kubernetes node is cordoned. Finish maintenance and restore scheduling before retrying")
		}
		if a.Talos == "" {
			p.Block(n, "unknown", "unknown Talos version")
		} else if a.Talos != talos {
			p.Change(n, "talos-version", fmt.Sprintf("plan Talos migration to %s", talos))
		}
	}
}
