package observe

import (
	"slices"
	"strings"
	"testing"

	machine "github.com/siderolabs/talos/pkg/machinery/api/machine"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
)

func TestVoterEndpoints(t *testing.T) {
	c := instance.Config{Tunnel: &networkplan.ResolvedNetwork{
		Hub: "hub", Operator: &networkplan.WireGuardPeer{},
		ControlPlanes: map[string]bool{"hub": true, "east": true, "west": true},
		Peers: map[string]networkplan.WireGuardPeer{
			"hub": {Address: hubNodeIP}, "east": {Address: eastIP}, "west": {Address: westIP},
		},
		Members: networkplan.Topology{
			hubNodeIP: {Endpoint: "192.0.2.1:51820"}, eastIP: {Endpoint: "192.0.2.2:51820"}, westIP: {},
		},
	}}
	for name, want := range map[string][]string{
		"hub": {hubNodeIP}, "east": {eastIP, hubNodeIP}, "west": {hubNodeIP},
	} {
		if got := voterEndpoints(c, name); !slices.Equal(got, want) {
			t.Fatalf("%s endpoints %v, want %v", name, got, want)
		}
	}
	c.Tunnel.Hub = "east"
	if got := voterEndpoints(c, "west"); !slices.Equal(got, []string{eastIP}) || c.NodeAddress("west") != westIP {
		t.Fatal("outbound voter did not follow the selected gateway while retaining its private address")
	}
}

func TestControlPlaneHealth(t *testing.T) {
	names := []string{"a", "b", "c"}
	roster := map[string]uint64{"a": 1, "b": 2, "c": 3}
	a := voterReport{uuid: "host-a", local: 1, leader: 1, term: 4, voters: roster}
	b := voterReport{uuid: "host-b", local: 2, leader: 1, term: 4, voters: roster}
	check := func(x, y voterReport, quorum bool, text string) {
		t.Helper()
		h, err := combineVoters(names, []voterReport{x, y, {}})
		if err != nil || h.Quorum() != quorum || !strings.Contains(h.String(), text) || strings.Contains(h.String(), "confirmed quorum loss") || h.Reachable["c"] {
			t.Fatal(h, err)
		}
	}
	check(a, b, true, "degraded, 2 of 3")
	check(a, voterReport{}, false, "insufficient evidence")
	bad := b
	bad.local = 3
	if _, err := combineVoters(names, []voterReport{a, bad, {}}); err == nil {
		t.Fatal("accepted a different local member ID")
	}
	// Repeated leaderless samples can be a transient election.
	for range 2 {
		check(voterReport{uuid: "host-a", local: 1, term: 4}, voterReport{uuid: "host-b", local: 2, term: 4}, false, "no etcd leader observed")
	}
	a.leader, b.leader, a.term, b.term = 2, 2, 5, 5
	check(a, b, true, "degraded, 2 of 3")
	// The declarations can be ahead of enrollment or a replacement.
	// Only the observed membership determines the required majority.
	a.voters = map[string]uint64{"a": 1, "b": 2}
	b.voters = a.voters
	check(a, b, true, "2 healthy etcd voters")
	check(voterReport{}, b, false, "insufficient evidence")
	a.voters, a.leader = map[string]uint64{"a": 1}, 1
	check(a, voterReport{}, true, "1 healthy etcd voter")
}

func TestPostRemovalVoters(t *testing.T) {
	c := instance.Config{Machines: map[string]coreapi.Machine{"a": {Role: "controlplane", Hostname: "alpha"}, "b": {Role: "controlplane"}, "c": {Role: "controlplane"}},
		Tunnel: &networkplan.ResolvedNetwork{Peers: map[string]networkplan.WireGuardPeer{"a": {Address: hubNodeIP}, "b": {Address: eastIP}, "c": {Address: westIP}}}}
	members := []*machine.EtcdMember{
		{Hostname: "alpha", Id: 1, PeerUrls: []string{"https://10.68.0.1:2380"}, ClientUrls: []string{"https://10.68.0.1:2379"}},
		{Hostname: "b", Id: 2, PeerUrls: []string{"https://10.68.0.2:2380"}, ClientUrls: []string{"https://10.68.0.2:2379"}},
	}
	if ids, err := declaredVoters(c, members); err != nil || len(ids) != 2 || ids["a"] != 1 || ids["b"] != 2 {
		t.Fatal(ids, err)
	}
	members[1].PeerUrls = []string{"https://10.68.0.3:2380"}
	if _, err := declaredVoters(c, members); err == nil {
		t.Fatal("accepted a different peer URL")
	}
}
