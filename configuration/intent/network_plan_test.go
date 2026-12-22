package intent

import (
	"maps"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/api"
)

func TestDirectAndRelayedPaths(t *testing.T) {
	m := Topology{}
	for _, member := range []networkingapi.NetworkMember{
		{Address: "10.68.0.1", Endpoint: "192.0.2.1:51820"},
		{Address: "10.68.0.10", Endpoint: "192.0.2.10:51820", Relay: true},
		{Address: "10.68.0.2", Endpoint: "192.0.2.2:51999", Relay: true},
		{Address: "10.68.0.42"}, {Address: "10.68.0.43", Routes: []string{"192.168.1.0/24"}},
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
			for _, dst := range remote.Routes {
				want[dst] = next
			}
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
	for _, local := range []string{"10.68.0.42", "10.68.0.43"} {
		links, err := m.LinksVia(local, "10.68.0.10")
		if err != nil {
			t.Fatal(err)
		}
		for _, link := range links {
			for _, prefix := range link.AllowedIPs {
				if prefix != link.Peer.Address+"/32" && link.Peer.Address != "10.68.0.10" {
					t.Fatal("failover left an indirect route on the wrong peer", prefix)
				}
			}
		}
		if _, err := m.LinksVia(local, "10.68.0.1"); err == nil {
			t.Fatal("a direct endpoint without relay permission accepted transit")
		}
	}
	delete(m, "10.68.0.2")
	delete(m, "10.68.0.10")
	if _, err := m.Links("10.68.0.42"); err == nil {
		t.Fatal("silently selected an unauthorized relay")
	}
}

func TestNetworkSelectionAndRoutes(t *testing.T) {
	for _, spec := range []string{"{talos: v1.14.8}", "\n  talos: v1.14.8"} {
		f := Files{"x.yaml": []byte("apiVersion: chomage.dev/v1\nkind: Cluster\nmetadata: {name: workshop}\nspec: " + spec + " # kept\n")}
		if err := f.SelectNetwork("backbone"); err != nil {
			t.Fatal(err)
		}
		rr, err := f.resources()
		var cl coreapi.ClusterSpec
		if err != nil || content(rr[0], &cl) != nil || cl.Network != "backbone" || cl.Talos != "v1.14.8" {
			t.Fatal("failed to preserve Cluster", err)
		}
	}
	c := Config{Networks: map[string]networkingapi.Network{"home": {Subnet: "10.69.0.0/24"}, "backbone": {Subnet: "10.68.0.0/24"}}}
	if c.bind(nil) == nil {
		t.Fatal("ambiguous Kubernetes network accepted")
	}
	c.Cluster.Network = "backbone"
	for _, route := range []string{"10.68.0.0/24", "10.244.0.0/24", "0.0.0.0/0", "192.168.1.1/24", "192.168.1.0/24"} {
		c.NetworkMembers = map[string]networkingapi.NetworkMember{"pi": {Network: "home", Address: "10.69.0.1", Key: "pi", Routes: []string{route}}}
		if err := c.bind(KeySet{"pi": {Type: "wireguard"}}); (err == nil) != (route == "192.168.1.0/24") {
			t.Fatal(route, err)
		}
	}
}

func TestStableOverlapDiagnostic(t *testing.T) {
	c := Config{
		Networks: map[string]networkingapi.Network{"backbone": {Subnet: "10.68.0.0/24"}},
		NetworkMembers: map[string]networkingapi.NetworkMember{
			"a": {Network: "backbone", Address: "10.68.0.1", Key: "a", Routes: []string{"192.168.1.0/24"}},
			"b": {Network: "backbone", Address: "10.68.0.2", Key: "b", Routes: []string{"192.168.2.0/24"}},
			"c": {Network: "backbone", Address: "10.68.0.3", Key: "c", Routes: []string{"192.168.0.0/16"}},
		},
	}
	keys := KeySet{"a": {Type: "wireguard"}, "b": {Type: "wireguard"}, "c": {Type: "wireguard"}}
	for range 32 {
		if err := c.validateNetworks(keys); err == nil || err.Error() != "NetworkMember c prefix 192.168.0.0/16 overlaps NetworkMember a prefix 192.168.1.0/24" {
			t.Fatal(err)
		}
	}
}
