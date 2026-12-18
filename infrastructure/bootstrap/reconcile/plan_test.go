package reconcile

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
)

func sample(t *testing.T) (intent.Config, State) {
	t.Helper()
	c, err := intent.Load("../../../examples/chomage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile("../../../examples/observed.json")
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
		edit func(*intent.Config, *State)
	}{
		{"unknown", func(_ *intent.Config, s *State) { s.Machines = nil }},
		{"identity-mismatch", func(_ *intent.Config, s *State) {
			a := s.Machines["beacon"]
			a.Identity.Bytes += 512
			s.Machines["beacon"] = a
		}},
		{"identity-mismatch", func(_ *intent.Config, s *State) {
			a := s.Machines["beacon"]
			a.Identity.UUID = "other"
			a.Phase = Debian
			s.Machines["beacon"] = a
		}},
		{"foreign", func(_ *intent.Config, s *State) { s.SystemUID = "different" }},
		{"quorum", func(_ *intent.Config, s *State) { s.HealthyVoters = 0 }},
		{"membership", func(_ *intent.Config, s *State) { s.Voters = 3 }},
		{"invalid", func(c *intent.Config, _ *State) { c.Machines = nil }},
		{"orphan", func(_ *intent.Config, s *State) { s.Machines["old"] = Machine{} }},
		{"retired", func(c *intent.Config, s *State) {
			old := "a77389ac-b9e3-4368-b731-b326b21008ad"
			c.Retired = map[string]string{"old": old}
			s.Machines["old"] = Machine{Identity: intent.Identity{UUID: old}}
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
