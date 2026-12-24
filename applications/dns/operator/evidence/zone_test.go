package evidence

import (
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/external-dns/endpoint"
)

var zone = Zone{
	Provider: "example", InstallationID: "e6d51aa7-9c2e-4441-8c43-495a53ce720b",
	AccountID: "account", ZoneID: "zone",
	Domain: "example.org",
}

func TestRecoveredIdentity(t *testing.T) {
	const name = "www.example.org"
	if zone.OwnerID() != "chomage-fe93e4e642095c533e4ad7f028201221" || MarkerName(name, "A") != "_chomage-a.www.example.org" ||
		MarkerName(zone.Domain, "AAAA") != "_chomage-aaaa.example.org" || zone.ChildName(name, "A") == zone.ChildName(name, "AAAA") {
		t.Fatal("incorrect ExternalDNS registry identity")
	}
	for _, change := range []func(*Zone){
		func(z *Zone) { z.InstallationID = "ae968d32-d6d1-4b31-9c48-f6829cb49ad6" },
		func(z *Zone) { z.AccountID = strings.Repeat("3", 32) },
		func(z *Zone) { z.ZoneID = strings.Repeat("4", 32) },
	} {
		other := zone
		change(&other)
		if other.Validate() != nil || other.OwnerID() == zone.OwnerID() || other.Namespace() == zone.Namespace() || other.ChildName(name, "A") == zone.ChildName(name, "A") {
			t.Fatal("new binding inherited previous identity")
		}
	}
}

func TestSetScope(t *testing.T) {
	for _, set := range []Set{
		{"badexample.org", "A", []string{}}, {"*.example.org", "A", []string{}},
		{"example.org", "A", nil}, {"example.org", "A", []string{"::1"}}, {"example.org", "BOGUS", []string{}},
		{"example.org", "AAAA", []string{"::ffff:192.0.2.1"}}, {"example.org", "AAAA", []string{"fe80::1%eth0"}},
		{strings.Repeat(strings.Repeat("a", 59)+".", 4) + "example.org", "A", []string{}},
	} {
		if _, err := zone.Index([]Set{set}); err == nil {
			t.Fatalf("accepted invalid %s set", set.Type)
		}
	}
	answers, err := CanonicalTargets("AAAA", []string{"2001:0db8::1", "2001:db8::1", "2001:db8::2"})
	if err != nil || !slices.Equal(answers, []string{"2001:db8::1", "2001:db8::2"}) {
		t.Fatal("incorrect IPv6 union", err)
	}
}

func TestRecordData(t *testing.T) {
	long := strings.Repeat("x", 255)
	answers, err := CanonicalTargets("TXT", []string{long + "y", `"a" "b"`, "ab", `"ab"`, " Case  "})
	if err != nil || !slices.Equal(answers, []string{`" Case  "`, `"a" "b"`, `"ab"`, `"` + long + `" "y"`}) {
		t.Fatal(answers, err)
	}
	for _, bad := range [][2]string{{"CNAME", "relative"}, {"SRV", "1 2 65536 example.org."}, {"TXT", `"a" ;ignored`}, {"TXT", "\"a\"\nother IN A 192.0.2.2"}, {"SRV", "0 0 1 relative"}} {
		if _, err := CanonicalTargets(bad[0], []string{bad[1]}); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func TestProviderOwnership(t *testing.T) {
	s := Set{"www.example.org", "A", []string{"192.0.2.1"}}
	sets := []Set{s}
	labels := endpoint.Labels{endpoint.OwnerLabelKey: zone.OwnerID(), endpoint.ResourceLabelKey: "crd/" + zone.Namespace() + "/" + zone.ChildName(s.Domain, s.Type)}
	marker := endpoint.NewEndpoint(MarkerName(s.Domain, s.Type), "TXT", labels.SerializePlain(true))
	answer := endpoint.NewEndpoint(s.Domain, s.Type, slices.Clone(s.Targets)...)
	records := []*endpoint.Endpoint{answer, marker}
	if !zone.matches(records, sets, nil, false) || !zone.matches(records, nil, sets, false) {
		t.Fatal("owned answer rejected")
	}
	if zone.matches(records, nil, nil, true) || zone.matches(records[:1], sets, nil, true) || zone.matches(records[1:], sets, nil, true) {
		t.Fatal("accepted incomplete ownership")
	}
	answer.Targets[0] = "192.0.2.2"
	if zone.matches(records, sets, nil, false) || zone.matches(records, nil, sets, false) {
		t.Fatal("accepted wrong answer")
	}
	sets[0].Targets = []string{}
	if !zone.matches(records, sets, nil, true) || zone.matches(records, sets, nil, false) || !zone.matches(nil, sets, nil, false) {
		t.Fatal("incorrect withdrawal")
	}
	labels[endpoint.OwnerLabelKey] = "other"
	marker.Targets[0] = labels.SerializePlain(true)
	if zone.matches(records, sets, nil, true) {
		t.Fatal("accepted foreign ownership")
	}
}
