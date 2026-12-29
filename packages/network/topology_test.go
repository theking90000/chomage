package network

import (
	"net/netip"
	"reflect"
	"testing"
)

func TestRelayWithdrawal(t *testing.T) {
	const subnet = "10.68.0.0/24"
	laptop := Member{Address: "10.68.0.3", PublicKey: "xUcY1EKI+qLoYEw8bfiAYMpNALQjdADWLIhD3nwvHXk="}
	phone := Member{Address: "10.68.0.254", PublicKey: "bcaSWvPBkiW5cYReGT4iXvdOFyh0ts2eEZXSkh5hRHo="}
	first := Member{Address: "10.68.0.2", PublicKey: "Ddd7cN+c15PzssB2EbipOsbyJquv2vORfrYVX+0sgF8=", Endpoint: "192.0.2.2:51820", Relay: true}
	second := Member{Address: "10.68.0.10", PublicKey: "tg74mEXcRGTdMuIuZYY1PzwwX+d6oyco9rg+w6V+pxY=", Endpoint: "192.0.2.10:51820", Relay: true}
	members := map[string]Member{"laptop": laptop, "phone": phone, "z": first, "a": second}
	r, err := plan(subnet, members)
	if err != nil {
		t.Fatal(err)
	}
	// The lowest numeric address wins, independent of name or string order.
	want := []Peer{
		{PublicKey: first.PublicKey, Endpoint: first.Endpoint, AllowedIPs: []string{"10.68.0.2/32", "10.68.0.254/32"}},
		{PublicKey: second.PublicKey, Endpoint: second.Endpoint, AllowedIPs: []string{"10.68.0.10/32"}},
	}
	if got := r.topology("laptop").Peers; !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected peers: %+v", got)
	}
	delete(members, "z")
	r, err = plan(subnet, members)
	if err != nil {
		t.Fatal(err)
	}
	for name, ips := range map[string][]string{
		"laptop": {"10.68.0.10/32", "10.68.0.254/32"},
		"phone":  {"10.68.0.3/32", "10.68.0.10/32"},
	} {
		want := []Peer{{PublicKey: second.PublicKey, Endpoint: second.Endpoint, AllowedIPs: ips}}
		if got := r.topology(name).Peers; !reflect.DeepEqual(got, want) {
			t.Fatalf("%s after withdrawal: %+v", name, got)
		}
	}
	second.Relay = false
	members["a"] = second
	if _, err := plan(subnet, members); err == nil {
		t.Fatal("routed between outbound-only members without an explicit relay")
	}
}

func TestDirectPair(t *testing.T) {
	const subnet = "10.68.0.0/30"
	node := Member{Address: "10.68.0.1", PublicKey: "Ddd7cN+c15PzssB2EbipOsbyJquv2vORfrYVX+0sgF8=", Endpoint: "192.0.2.10:51820"}
	client := Member{Address: "10.68.0.2", PublicKey: "xUcY1EKI+qLoYEw8bfiAYMpNALQjdADWLIhD3nwvHXk="}
	members := map[string]Member{"node": node, "client": client}
	r, err := plan(subnet, members)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]Topology{
		"node": {
			Address: "10.68.0.1/32",
			Peers:   []Peer{{PublicKey: client.PublicKey, AllowedIPs: []string{"10.68.0.2/32"}}},
		},
		"client": {
			Address: "10.68.0.2/32",
			Peers:   []Peer{{PublicKey: node.PublicKey, Endpoint: node.Endpoint, AllowedIPs: []string{"10.68.0.1/32"}}},
		},
	} {
		if got := r.topology(name); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: %+v", name, got)
		}
	}
	for conflict, invalid := range map[string]Member{
		"address":   {Address: node.Address, PublicKey: client.PublicKey},
		"publicKey": {Address: client.Address, PublicKey: node.PublicKey},
		"endpoint":  {Address: client.Address, PublicKey: client.PublicKey, Endpoint: node.Endpoint},
	} {
		members["client"] = invalid
		if _, err := plan(subnet, members); err == nil {
			t.Errorf("accepted a duplicate %s", conflict)
		}
	}
	members["client"] = client
	delete(members, "node")
	r, err = plan(subnet, members)
	if err != nil || !reflect.DeepEqual(r.topology("client"), Topology{Address: "10.68.0.2/32", Peers: []Peer{}}) {
		t.Fatalf("expected an explicit empty peer list after withdrawal: %v", err)
	}
}

func TestRelayPair(t *testing.T) {
	relay := View{Subnet: netip.MustParsePrefix("10.68.0.0/29"), Member: Member{Address: "10.68.0.2", PublicKey: "relay", Endpoint: "192.0.2.1:51820", Relay: true},
		Topology: Topology{Peers: []Peer{{AllowedIPs: []string{"10.68.0.1/32", "10.68.0.4/32"}}}}}
	pair, err := NewRelayPair(relay, "a", "b")
	if err != nil || pair.From.Address != "10.68.0.3" || pair.To.Address != "10.68.0.5" {
		t.Fatalf("unexpected allocation: %+v %v", pair, err)
	}
	for _, v := range []View{pair.From, pair.To} {
		if len(v.Topology.Peers) != 1 || v.Topology.Peers[0].PublicKey != "relay" {
			t.Fatal("unexpected route")
		}
	}
	relay.Topology.Peers = append(relay.Topology.Peers, pair.Peers[:]...)
	if _, err := NewRelayPair(relay, "c", "d"); err == nil {
		t.Fatal("allocated occupied or broadcast address")
	}
}
