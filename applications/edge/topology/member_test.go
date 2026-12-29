package topology

import (
	"net/netip"
	"testing"
	"time"
)

func TestSelection(t *testing.T) {
	local := []Local{{"uplink0", netip.MustParseAddr("203.0.113.1")}, {"uplink0", netip.MustParseAddr("2001:db8::1")}, {"wg0", netip.MustParseAddr("10.0.0.2")}}
	now := time.Now()
	for _, tc := range []struct {
		m            Member
		reason, addr string
	}{
		{Member{Interface: "uplink0", Family: "IPv6"}, "Resolved", "2001:db8::1"},
		{Member{Address: "2001:db8::1"}, "Resolved", "2001:db8::1"},
		{Member{Subnet: "2001:db8::/64"}, "Resolved", "2001:db8::1"},
		{Member{Subnet: "10.0.0.0/8"}, "Resolved", "10.0.0.2"},
		{Member{Address: "10.0.0.2"}, "Resolved", "10.0.0.2"},
		{Member{Subnet: "0.0.0.0/0"}, "Ambiguous", ""},
		{Member{Interface: "missing", Family: "IPv4"}, "NoMatch", ""},
		{Member{Address: "10.0.0.1", Subnet: "10.0.0.0/24"}, "InvalidSelector", ""},
		{Member{Address: "127.0.0.1"}, "InvalidSelector", ""},
	} {
		tc.m.Machine = "paris"
		o := tc.m.Resolve(local, 2, now)
		if o.Reason != tc.reason || o.Address != tc.addr || o.Address == "10.0.0.2" && o.Interface != "wg0" {
			t.Fatal(tc.m, o)
		}
		if !o.Fresh(2, now) || o.Fresh(3, now) || o.Fresh(2, now.Add(90*time.Second)) || o.Fresh(2, now.Add(-time.Second)) {
			t.Fatal(o)
		}
	}
}
