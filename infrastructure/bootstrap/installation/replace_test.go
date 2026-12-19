package installation

import (
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
)

func TestReplacementRequiresTwoSurvivors(t *testing.T) {
	const third = "78591405-c5b9-453b-a553-186dc2b343a5"
	c := intent.Config{Tunnel: &intent.Tunnel{Hub: "b"}, Machines: map[string]intent.Machine{
		"a": {Role: "controlplane"}, "b": {Role: "controlplane"}, "c": {Role: "controlplane"},
	}}
	r := replacement{
		live: observe.Membership{UID: systemUID, Nodes: map[string]string{"a": debianID, "b": installedID, "c": third}},
		node: observe.FailedNode{Host: "a", UID: "78591406-c5b9-453b-a553-186dc2b343a5", UUID: debianID, Revision: "12"},
		health: observe.Health{
			Voters: map[string]uint64{"a": 1, "b": 2, "c": 3}, Leader: 2,
			Healthy: map[string]bool{"b": true, "c": true}, Reachable: map[string]bool{},
			UUIDs: map[string]string{"b": installedID, "c": third},
		},
	}
	must(t, r.safe(c, "a"))
	r.health.Reachable["a"] = true
	if r.safe(c, "a") == nil {
		t.Fatal("accepted a returning member")
	}
	delete(r.health.Reachable, "a")
	delete(r.health.Voters, "a")
	must(t, r.safe(c, "a")) // resume after verified removal
	r.health.Healthy["c"] = false
	if r.safe(c, "a") == nil {
		t.Fatal("accepted a second failure")
	}
	r.health.Healthy["c"] = true
	r.health.UUIDs["c"] = debianID
	if r.safe(c, "a") == nil {
		t.Fatal("accepted a different surviving machine")
	}
}
