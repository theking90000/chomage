package observe

import (
	"strings"
	"testing"

	machine "github.com/siderolabs/talos/pkg/machinery/api/machine"

	"github.com/theking90000/chomage/configuration/intent"
)

func TestControlPlaneHealth(t *testing.T) {
	names := []string{"a", "b", "c"}
	roster := map[string]uint64{"a": 1, "b": 2, "c": 3}
	a := voterReport{uuid: "host-a", local: 1, leader: 1, term: 4, voters: roster}
	b := voterReport{uuid: "host-b", local: 2, leader: 1, term: 4, voters: roster}
	check := func(x, y voterReport, quorum bool, text string) {
		t.Helper()
		h, err := combineVoters(names, []voterReport{x, y, {}})
		if err != nil || h.Quorum() != quorum || !strings.Contains(h.String(), text) || h.Reachable["c"] {
			t.Fatal(h, err)
		}
	}
	check(a, b, true, "degraded, 2 of 3")
	check(a, voterReport{}, false, "insufficient evidence")
	noLeader := voterReport{uuid: "host-a", local: 1, leaderless: true}
	check(noLeader, voterReport{}, false, "insufficient evidence")
	check(noLeader, voterReport{uuid: "host-b", local: 2, leaderless: true}, false, "confirmed quorum loss")
	b.local = 3
	if _, err := combineVoters(names, []voterReport{a, b, {}}); err == nil {
		t.Fatal("accepted a different local member ID")
	}
}

func TestPostRemovalVoters(t *testing.T) {
	c := intent.Config{Machines: map[string]intent.Machine{"a": {Role: "controlplane", Hostname: "alpha"}, "b": {Role: "controlplane"}, "c": {Role: "controlplane"}},
		Tunnel: &intent.Tunnel{Peers: map[string]intent.TunnelPeer{"a": {Address: hubNodeIP}, "b": {Address: eastIP}, "c": {Address: westIP}}}}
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
