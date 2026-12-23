package plan

import (
	"slices"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/theking90000/chomage/applications/dns/api"
)

const installation = "e6d51aa7-9c2e-4441-8c43-495a53ce720b"

var now = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func meta(name string) metav1.ObjectMeta {
	return metav1.ObjectMeta{Name: name, UID: types.UID("uid-" + name), Generation: 1, ResourceVersion: "5"}
}
func zone(name, domain string) api.DNSZone {
	return api.DNSZone{ObjectMeta: meta(name), Spec: api.ZoneSpec{Domain: domain, Provider: "cloudflare", Key: "opaque-example"}}
}
func record(name, domain, value string) api.DNSRecord {
	return api.DNSRecord{ObjectMeta: meta(name), Spec: api.RecordSpec{Domain: domain, Type: "A", Value: value}}
}

func TestSelectBeforeReadiness(t *testing.T) {
	parent, local := zone("parent", "example.org"), zone("child", "eu.example.org")
	r := record("first", "www.eu.example.org", "192.0.2.1")
	run := func(zones ...api.DNSZone) Finding {
		return Build(installation, zones, []api.DNSRecord{r}).Records[r.Name]
	}
	if got := run(local, parent); got.Proposal == nil || got.Proposal.Zone != "child" || got.Reason != "PublicationDisabled" {
		t.Fatal("wrong most specific zone", got)
	}
	if got := Build("", []api.DNSZone{parent}, []api.DNSRecord{r}); got.Records[r.Name].Reason != "InstallationIDRequired" {
		t.Fatal("missing installation identity not reported")
	}
	deletion := metav1.NewTime(now)
	local.DeletionTimestamp = &deletion
	if got := run(parent, local); got.Reason != "ZoneTerminating" || got.Proposal != nil {
		t.Fatal("fell back to parent", got)
	}
	other := zone("other", local.Spec.Domain)
	if run(other, local, parent).Reason != "AmbiguousZone" {
		t.Fatal("ignored pending tie")
	}
	r.Spec.Zone = "other"
	if got := run(other, local, parent); got.Proposal == nil || got.Proposal.Zone != "other" {
		t.Fatal("explicit selection failed", got)
	}
	if run(parent, local).Reason != "ZoneNotFound" {
		t.Fatal("fell back from absent explicit zone")
	}
	r.Spec.Zone, r.Spec.Domain = "", "badexample.org"
	if run(parent).Reason != "ZoneNotFound" {
		t.Fatal("matched partial label")
	}
}

func TestCandidateUnionsAndConflicts(t *testing.T) {
	z := zone("primary", "example.org")
	a, b, c := record("a", "www.example.org", "192.0.2.2"), record("b", "www.example.org", "192.0.2.1"), record("c", "www.example.org", "192.0.2.2")
	v6 := record("v6", a.Spec.Domain, "2001:0db8::1")
	v6.Spec.Type = "AAAA"
	p := Build(installation, []api.DNSZone{z}, []api.DNSRecord{b, c, v6, a})
	proposal := p.Records["a"].Proposal
	if len(p.Sets) != 2 || proposal == nil || proposal.Contributors != 3 || !slices.Equal(proposal.Targets, []string{"192.0.2.1", "192.0.2.2"}) ||
		p.Records["v6"].Proposal.Targets[0] != "2001:db8::1" {
		t.Fatal("distinct UIDs lost or addresses merged across families", p)
	}
	c.Spec.Value = "::ffff:192.0.2.2"
	p = Build(installation, []api.DNSZone{z}, []api.DNSRecord{b, c, v6, a})
	if p.Records["a"].Reason != "ClaimConflict" || p.Records["c"].Reason != "InvalidRecord" || len(p.Sets) != 1 || p.Records["v6"].Proposal == nil {
		t.Fatal("invalid contributor must block its set only", p)
	}
	second := zone("other", "example.org")
	z.Spec.ZoneID = strings.Repeat("a", 32)
	second.Spec.ZoneID = z.Spec.ZoneID
	a.Spec.Zone = z.Name
	p = Build(installation, []api.DNSZone{z, second}, []api.DNSRecord{a})
	if len(p.Sets) != 1 || p.Records["a"].Proposal == nil {
		t.Fatal("a zone ID alone cannot establish duplicate ownership", p)
	}
}

func TestProviderIndependentRecords(t *testing.T) {
	z := zone("primary", "example.org")
	z.Spec.Provider, z.Spec.ZoneID = "custom.example", "Z123"
	other := zone("secondary", "example.net")
	other.Spec.ZoneID = z.Spec.ZoneID
	a := record("first", "shop.example.org", "WWW.example.org.")
	a.Spec.Type = "CNAME"
	b := record("second", a.Spec.Domain, "www.example.org.")
	b.Spec.Type = "CNAME"
	srv := record("service", "_sip._tcp.example.org", "10 5 5060 SIP.example.org.")
	srv.Spec.Type = "SRV"
	run := func() Plan { return Build(installation, []api.DNSZone{z, other}, []api.DNSRecord{a, b, srv}) }
	p := run()
	if len(p.Sets) != 2 || p.Records["first"].Proposal.Contributors != 2 || !slices.Equal(p.Records["first"].Proposal.Targets, []string{"www.example.org."}) || p.Records["service"].Proposal.Targets[0] != "10 5 5060 sip.example.org." {
		t.Fatal(p)
	}
	for _, kind := range []string{"CNAME", "TXT"} {
		b.Spec.Type, b.Spec.Value = kind, "other.example.org."
		p = run()
		if len(p.Sets) != 1 || p.Records["first"].Reason != "ClaimConflict" || p.Records["second"].Reason != "ClaimConflict" || p.Records["service"].Proposal == nil {
			t.Fatal(p)
		}
	}
}
