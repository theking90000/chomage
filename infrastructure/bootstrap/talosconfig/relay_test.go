package talosconfig

import (
	"bytes"
	"testing"

	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/infrastructure/networking"
)

func TestPreserveWorkingRelay(t *testing.T) {
	f, secrets := peerFixture(t)
	op, err := networking.PublicKey(bytes.Repeat([]byte{25}, 32))
	must(t, err)
	tun := f.c.Tunnel
	tun.Operator = &networkplan.WireGuardPeer{PublicKey: op, Address: "10.68.0.254"}
	laptop, err := networking.PublicKey(bytes.Repeat([]byte{52}, 32))
	must(t, err)
	tun.External = map[string]string{"10.68.0.42": laptop}
	tun.Members = networkplan.Topology{
		"10.68.0.42": {Address: "10.68.0.42"},
		"10.68.0.1":  {Address: "10.68.0.1", Machine: "beacon", Endpoint: tun.Endpoint, Relay: true},
		"10.68.0.2":  {Address: "10.68.0.2", Machine: "west", Endpoint: "192.0.2.20:51999", Relay: true},
		"10.68.0.3":  {Address: "10.68.0.3", Machine: "east"},
		"10.68.0.4":  {Address: "10.68.0.4", Machine: "ahead"},
	}
	for _, name := range []string{"west", "east", "ahead"} {
		f.enroll(t, name)
	}
	raw := initialPayload(t, f, secrets)
	_, c, err := f.c.JoinNetworks()
	must(t, err)
	backup, err := WithRelay(raw, c, "ahead", c.Tunnel, "10.68.0.1", "10.68.0.2")
	must(t, err)
	defer clear(backup)
	if len(backup) == 0 {
		t.Fatal("no change on primary failure")
	}
	if _, err := WithRelay(raw, c, "ahead", c.Tunnel, "10.68.0.1", "10.68.0.3"); err == nil {
		t.Fatal("used an unauthorized relay")
	}
	if next, err := WithNetworks(backup, c, "ahead", nil, nil); err != nil || next != nil {
		t.Fatal("ordinary reconciliation disturbed the standby route", err)
	}

	// Add a second network while the management network uses the backup.
	home := &networkplan.ResolvedNetwork{Name: "home", Subnet: "10.69.0.0/24", Peers: map[string]networkplan.WireGuardPeer{}, Members: networkplan.Topology{}}
	keys := map[string][]byte{}
	for i, id := range []string{"beacon", "west", "east", "ahead"} {
		m := tun.Members[c.NodeAddress(id)]
		m.Address, m.Key = "10.69.0."+m.Address[len(m.Address)-1:], id
		keys[id] = bytes.Repeat([]byte{byte(40 + i)}, 32)
		pub, err := networking.PublicKey(keys[id])
		must(t, err)
		home.Peers[id] = networkplan.WireGuardPeer{Address: m.Address, PublicKey: pub}
		home.Members[m.Address] = m
	}
	c.Additional = map[string]*networkplan.ResolvedNetwork{"home": home}
	both, err := WithNetworks(backup, c, "ahead", nil, keys)
	must(t, err)
	defer clear(both)
	switched, err := WithRelay(both, c, "ahead", home, "10.69.0.1", "10.69.0.2")
	must(t, err)
	defer clear(switched)
	if next, err := WithNetworks(switched, c, "ahead", nil, keys); err != nil || next != nil {
		t.Fatal("ordinary reconciliation disturbed a secondary network", err)
	}
	for _, net := range []*networkplan.ResolvedNetwork{c.Tunnel, home} {
		hops := net.Members.Relays()
		if _, err := WithRelay(switched, c, "ahead", net, hops[0], hops[1]); err == nil {
			t.Fatal("accepted a stale kernel observation")
		}
	}
}
