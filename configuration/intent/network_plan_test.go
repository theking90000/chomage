package intent

import (
	"maps"
	"testing"
)

func TestDirectAndRelayedPaths(t *testing.T) {
	m := Topology{}
	for _, member := range []NetworkMember{
		{Address: "10.68.0.1", Endpoint: "192.0.2.1:51820"},
		{Address: "10.68.0.10", Endpoint: "192.0.2.10:51820", Relay: true},
		{Address: "10.68.0.2", Endpoint: "192.0.2.2:51999", Relay: true},
		{Address: "10.68.0.42"}, {Address: "10.68.0.43"},
	} {
		m[member.Address] = member
	}
	for local := range m {
		links, err := m.Links(local)
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]string{}
		for ip, remote := range m {
			if ip == local {
				continue
			}
			next := ip
			if remote.Endpoint == "" && m[local].Endpoint == "" {
				next = "10.68.0.2"
			}
			want[ip+"/32"] = next
		}
		got := map[string]string{}
		for _, link := range links {
			for _, ip := range link.AllowedIPs {
				if got[ip] != "" {
					t.Fatal("duplicate route", ip)
				}
				got[ip] = link.Peer.Address
			}
		}
		if !maps.Equal(got, want) {
			t.Fatalf("%s routes %v, want %v", local, got, want)
		}
	}
	delete(m, "10.68.0.2")
	delete(m, "10.68.0.10")
	if _, err := m.Links("10.68.0.42"); err == nil {
		t.Fatal("silently selected an unauthorized relay")
	}
}
