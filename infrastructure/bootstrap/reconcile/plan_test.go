package reconcile

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
)

func sample(t *testing.T) (instance.Config, State) {
	t.Helper()
	c, err := instance.Load("../../../tests/fixtures/offline/chomage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile("../../../tests/fixtures/offline/observed.json")
	if err != nil {
		t.Fatal(err)
	}
	var s State
	if err = json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	return c, s
}
func has(findings []Finding, code string) bool {
	return slices.ContainsFunc(findings, func(f Finding) bool { return f.Code == code })
}

func TestAllowsFlux(t *testing.T) {
	c, s := sample(t)
	for _, f := range []Flux{s.Flux, {}, {Observed: true}} {
		s.Flux = f
		p := Compare(c, s)
		if !p.AllowsFlux(c, s) {
			t.Fatal("blocked a healthy platform", p)
		}
		p.Change("coredns", "memory", "pending")
		if p.AllowsFlux(c, s) {
			t.Fatal("ignored pending memory change")
		}
	}
	s.Flux.Version = "v0.0.1"
	if Compare(c, s).AllowsFlux(c, s) {
		t.Fatal("ignored Flux version mismatch")
	}
	s.Flux = Flux{}
	s.HealthyVoters = 0
	if Compare(c, s).AllowsFlux(c, s) {
		t.Fatal("ignored missing quorum")
	}
}

func TestNoop(t *testing.T) {
	c, s := sample(t)
	before, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	p := Compare(c, s)
	if !p.Converged() || !reflect.DeepEqual(p, Compare(c, s)) {
		t.Fatal(p)
	}
	after, err := json.Marshal(s)
	if err != nil || string(before) != string(after) {
		t.Fatal("observation mutated")
	}
}

func TestOperatorEvidenceCannotBeReplayedOnAnotherTunnel(t *testing.T) {
	c := instance.Config{Tunnel: &networkplan.ResolvedNetwork{
		Endpoint: "203.0.113.8:51920", Hub: "beacon",
		Members: networkplan.Topology{
			"10.68.0.1": {Address: "10.68.0.1", Machine: "beacon", Endpoint: "203.0.113.8:51920"},
			"10.68.0.2": {Address: "10.68.0.2", Machine: "east"},
		},
		Peers: map[string]networkplan.WireGuardPeer{
			"beacon": {Address: "10.68.0.1", PublicKey: "hub"},
			"east":   {Address: "10.68.0.2", PublicKey: "worker"},
		},
		Operator: &networkplan.WireGuardPeer{Address: "10.68.0.254", PublicKey: "operator"},
	}}
	hub := TunnelEvidence{Address: "10.68.0.1", InternalIP: "10.68.0.1", PublicKey: "hub", ListenPort: 51920, PeerCount: 2, OperatorKey: "operator", OperatorAddress: "10.68.0.254"}
	worker := TunnelEvidence{Address: "10.68.0.2", InternalIP: "10.68.0.2", PublicKey: "worker", ListenPort: 51920, PeerCount: 1}
	if !matchesTunnel(c, "beacon", &hub) || !matchesTunnel(c, "east", &worker) {
		t.Fatal("only the hub should count the operator")
	}
	for _, edit := range []func(*TunnelEvidence){
		func(e *TunnelEvidence) { e.OperatorKey = "other" },
		func(e *TunnelEvidence) { e.OperatorAddress = "10.68.0.253" },
		func(e *TunnelEvidence) { e.PeerCount-- },
	} {
		got := hub
		edit(&got)
		if matchesTunnel(c, "beacon", &got) {
			t.Fatal("stale operator evidence")
		}
	}
	worker.OperatorKey = hub.OperatorKey
	if matchesTunnel(c, "east", &worker) {
		t.Fatal("worker claimed the operator")
	}
	c.Tunnel.Operator = nil
	hub.PeerCount--
	if matchesTunnel(c, "beacon", &hub) {
		t.Fatal("accepted recovery evidence without a recovery peer")
	}
}

func TestPhases(t *testing.T) {
	for phase, code := range map[Phase]string{Absent: "absent", Unreachable: "unreachable", Partial: "partial", Foreign: "foreign", Mismatch: "identity-mismatch", Debian: "prepare", Maintenance: "install", Repair: "repair", Phase("na"): "unknown"} {
		t.Run(string(phase), func(t *testing.T) {
			c, s := sample(t)
			a := s.Machines["beacon"]
			a.Phase = phase
			s.Machines["beacon"] = a
			p := Compare(c, s)
			if !has(p.Blockers, code) && !has(p.Changes, code) {
				t.Fatal(p)
			}
			if phase == Unreachable && len(p.Changes) > 0 {
				t.Fatal("network failure must never trigger deletion")
			}
		})
	}
}

func TestSafety(t *testing.T) {
	for _, test := range []struct {
		code string
		edit func(*instance.Config, *State)
	}{
		{"unknown", func(_ *instance.Config, s *State) { s.Machines = nil }},
		{"identity-mismatch", func(_ *instance.Config, s *State) {
			a := s.Machines["beacon"]
			a.Identity.Bytes += 512
			s.Machines["beacon"] = a
		}},
		{"identity-mismatch", func(_ *instance.Config, s *State) {
			a := s.Machines["beacon"]
			a.Identity.UUID = "other"
			a.Phase = Debian
			s.Machines["beacon"] = a
		}},
		{"foreign", func(_ *instance.Config, s *State) { s.SystemUID = "different" }},
		{"quorum", func(_ *instance.Config, s *State) { s.HealthyVoters = 0 }},
		{"membership", func(_ *instance.Config, s *State) { s.Voters = 3 }},
		{"invalid", func(c *instance.Config, _ *State) { c.Machines = nil }},
		{"orphan", func(_ *instance.Config, s *State) { s.Machines["old"] = Machine{} }},
		{"retired", func(c *instance.Config, s *State) {
			old := "a77389ac-b9e3-4368-b731-b326b21008ad"
			c.Retired = map[string]string{"old": old}
			s.Machines["old"] = Machine{Identity: coreapi.Identity{UUID: old}}
		}},
	} {
		t.Run(test.code, func(t *testing.T) {
			c, s := sample(t)
			test.edit(&c, &s)
			p := Compare(c, s)
			if !has(p.Blockers, test.code) || len(p.Changes) != 0 {
				t.Fatal(p)
			}
		})
	}
}

func TestInterruptedReconciliation(t *testing.T) {
	c, s := sample(t)
	installed := s.Machines["beacon"]
	// Only change observations. No saved step can authorize a replay.
	for _, step := range []struct {
		phase    Phase
		expected string
	}{{Debian, "prepare"}, {Maintenance, "install"}, {Partial, "partial"}, {Unreachable, "unreachable"}, {Installed, "repair-flux"}} {
		a := installed
		a.Phase = step.phase
		s.Machines["beacon"] = a
		s.Flux.SourceReady = false
		p := Compare(c, s)
		if !has(p.Blockers, step.expected) && !has(p.Changes, step.expected) {
			t.Fatal(p)
		}
		if step.phase != Debian && has(p.Changes, "prepare") || step.phase != Maintenance && has(p.Changes, "install") {
			t.Fatal("unsafe replay")
		}
	}
	s.Flux.SourceReady = true
	if p := Compare(c, s); !p.Converged() {
		t.Fatal(p)
	}
}

func TestQuorum(t *testing.T) {
	for _, v := range []struct {
		n, healthy   int
		stopping, ok bool
	}{
		{0, 0, false, false}, {1, 1, true, false}, {1, 1, false, true}, {3, 2, true, false}, {3, 3, true, true}, {3, 4, false, false}, {5, 3, false, true},
	} {
		if SafeToStop(v.n, v.healthy, v.stopping) != v.ok {
			t.Fatal(v)
		}
	}
}

func TestRetiredMachineAbsence(t *testing.T) {
	c, s := sample(t)
	const former = "a77389ac-b9e3-4368-b731-b326b21008ad"
	c.Retired = map[string]string{"former": former}
	for _, phase := range []Phase{Absent, Unreachable, Installed} {
		s.Machines["former"] = Machine{Identity: coreapi.Identity{UUID: former}, Phase: phase}
		plan := Compare(c, s)
		if plan.Converged() != (phase == Absent) || len(plan.Changes) > 0 {
			t.Fatal(phase, plan)
		}
	}
}
