package talosenrollment

import (
	"net/netip"
	"testing"

	"github.com/theking90000/chomage/packages/talos"
)

func TestBootstrapRequiresTheWholeGroup(t *testing.T) {
	a := &memberCheck{boot: "boot-a", uuid: "a", clusterID: "one", etcdCA: "ca"}
	b := &memberCheck{boot: "boot-b", uuid: "b", clusterID: "one", etcdCA: "ca"}
	group := []*memberCheck{b, a}
	empty := talos.EtcdObservation{Phase: "joining", Empty: true}
	a.state, b.state = empty, empty
	if bootstrap, err := needsBootstrap(group); err != nil || !bootstrap {
		t.Fatalf("all members verified empty: %v", err)
	}
	for _, state := range []talos.EtcdObservation{
		{}, {Phase: "joining"}, {Phase: "joining", Empty: true, MemberID: 1},
		{Phase: "joining", Empty: true, BootstrapRequested: true},
		{Phase: "joining", Empty: true, Failed: true},
		{Phase: "learner"}, {Phase: "left"}, {Phase: "member", MemberID: 1},
	} {
		b.state = state
		if bootstrap, err := needsBootstrap(group); bootstrap || err == nil {
			t.Fatalf("accepted partial or existing membership: %+v", state)
		}
	}
	b.state, b.boot = empty, ""
	if bootstrap, err := needsBootstrap(group); bootstrap || err == nil {
		t.Fatal("bootstrapped without an authenticated observation")
	}
	b.boot, b.clusterID = "boot-b", "two"
	if bootstrap, err := needsBootstrap(group); bootstrap || err == nil {
		t.Fatal("bootstrapped across different cluster identities")
	}
	b.clusterID = a.clusterID

	voters := []talos.EtcdMember{
		{ID: 1, Name: "a", PeerURLs: []string{"https://10.68.0.1:2380"}, ClientURLs: []string{"https://10.68.0.1:2379"}},
		{ID: 2, Name: "b", PeerURLs: []string{"https://10.68.0.2:2380"}, ClientURLs: []string{"https://10.68.0.2:2379"}},
	}
	a.state = talos.EtcdObservation{Phase: "member", Name: "a", Address: netip.MustParseAddr("10.68.0.1"), MemberID: 1, Term: 7, Leader: 1, Members: voters}
	b.state = talos.EtcdObservation{Phase: "member", Name: "b", Address: netip.MustParseAddr("10.68.0.2"), MemberID: 2, Term: 7, Leader: 1, Members: voters}
	if bootstrap, err := needsBootstrap(group); bootstrap || err != nil {
		t.Fatalf("healthy cluster must require no write: %v", err)
	}
	b.state.Leader = 0
	if bootstrap, err := needsBootstrap(group); bootstrap || err == nil {
		t.Fatal("lost quorum triggered bootstrap or convergence")
	}
	b.state.Leader = 1
	voters[1].PeerURLs[0] = "https://10.68.0.3:2380"
	if bootstrap, err := needsBootstrap(group); bootstrap || err == nil {
		t.Fatal("accepted a voter with a mismatched peer address")
	}
}
