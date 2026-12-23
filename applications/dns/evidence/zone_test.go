package evidence

import (
	"slices"
	"strings"
	"testing"
)

var zone = Zone{
	Provider: "cloudflare", InstallationID: "e6d51aa7-9c2e-4441-8c43-495a53ce720b",
	AccountID: "11111111111111111111111111111111", ZoneID: "22222222222222222222222222222222",
	Domain: "example.org",
}

func TestRecoveredIdentity(t *testing.T) {
	const name = "www.example.org"
	const marker = `"heritage=external-dns,external-dns/owner=chomage-b167d84fc25aa3d73e143dd5189dc49f,external-dns/resource=crd/chomage-dns-b167d84fc25aa3d73e143dd5189dc49f/dns-7f69364751abe3f4bc6d183f3763aede"`
	if zone.MarkerValue(name, "A") != marker || MarkerName(name, "A") != "_chomage-a.www.example.org" ||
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

func TestSourceReconstruction(t *testing.T) {
	const list = `{"apiVersion":"externaldns.k8s.io/v1alpha1","kind":"DNSEndpointList","metadata":{"resourceVersion":"14"},"items":[
   {"apiVersion":"externaldns.k8s.io/v1alpha1","kind":"DNSEndpoint","metadata":{"resourceVersion":"13","uid":"replacement",
     "namespace":"chomage-dns-b167d84fc25aa3d73e143dd5189dc49f","name":"dns-7f69364751abe3f4bc6d183f3763aede"},
    "spec":{"endpoints":[{"dnsName":"www.example.org","recordType":"A","targets":["192.0.2.1"]}]}}
 ]}`
	sets := []Set{{"www.example.org", "A", []string{"192.0.2.1", "192.0.2.1"}}}
	if err := zone.CheckSource(sets, []byte(list)); err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{
		{`"14"`, `"14","continue":"next"`},
		{`"13"`, `"13","deletionTimestamp":"2026-10-12T10:00:00Z"`},
		{"chomage-dns-b167d84fc25aa3d73e143dd5189dc49f", "chomage-apps"},
		{"dns-7f69364751abe3f4bc6d183f3763aede", "substitute"},
		{`"targets":`, `"labels":{"owner":"other"},"targets":`},
		{`{"dnsName":"www.example.org","recordType":"A","targets":["192.0.2.1"]}`, ""},
		{"192.0.2.1", "192.0.2.2"},
	} {
		if err := zone.CheckSource(sets, []byte(strings.Replace(list, pair[0], pair[1], 1))); err == nil {
			t.Fatalf("accepted source change %s", pair[1])
		}
	}
	empty := []byte(`{"apiVersion":"externaldns.k8s.io/v1alpha1","kind":"DNSEndpointList","metadata":{"resourceVersion":"15"},"items":[]}`)
	if zone.CheckSource(sets, empty) == nil || zone.CheckSource(nil, empty) == nil ||
		zone.CheckSource(append(sets, Set{"example.org", "AAAA", []string{"2001:db8::1"}}), []byte(list)) == nil {
		t.Fatal("empty or incomplete restored inventory passed")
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
