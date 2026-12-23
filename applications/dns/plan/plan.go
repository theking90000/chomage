// Package plan compares declarations without reading credentials or writing resources.
package plan

import (
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/theking90000/chomage/applications/dns/api"
	"github.com/theking90000/chomage/applications/dns/evidence"
)

type Finding struct {
	Reason, Message string
	Proposal        *api.Proposal
}

type Plan struct {
	Zones, Records map[string]Finding
	Sets           map[Key][]Member
}

// Key is scoped to a specific declaration. Only a separate, verified binding
// to the same UID and generation could turn this into a provider destination.
type Key struct {
	ZoneUID      string
	Domain, Type string
}

type Member struct {
	Name, UID  string
	Generation int64
	Value      string
}

var (
	disabled    = Finding{Reason: "PublicationDisabled", Message: "Provider verification, protected source writes and safe sync are unavailable. No provider changes are made."}
	missingID   = Finding{Reason: "InstallationIDRequired", Message: "Set spec.values.installationID on the DNS Application to a stable, lowercase UUIDv4."}
	terminating = Finding{Reason: "Terminating", Message: "This declaration is terminating. No cleanup is authorized."}
	conflict    = Finding{Reason: "ClaimConflict", Message: "Resolve conflicting zone bindings or incompatible record types, alias targets or invalid contributors."}
	invalid     = Finding{Reason: "InvalidRecord", Message: "Check the record name, domain, type, marker length and record data."}
	Incomplete  = Finding{Reason: "InventoryUnavailable", Message: "Check both DNS APIs and the isolated provider's access. Waiting for complete inventories."}
)

func matches(domain, zone string) bool {
	return zone != "" && (domain == zone || strings.HasSuffix(domain, "."+zone))
}

// Readiness is deliberately absent from selection. A pending, terminating or
// conflicting child zone must never redirect records to a broader parent.
func selectZone(zones []api.DNSZone, r api.RecordSpec) (*api.DNSZone, Finding) {
	var selected *api.DNSZone
	tie := false
	for i := range zones {
		z := &zones[i]
		if r.Zone != "" && r.Zone != z.Name || !matches(r.Domain, z.Spec.Domain) {
			continue
		}
		switch {
		case selected == nil || len(z.Spec.Domain) > len(selected.Spec.Domain):
			selected, tie = z, false
		case len(z.Spec.Domain) == len(selected.Spec.Domain):
			tie = true
		}
	}
	if selected == nil {
		return nil, Finding{Reason: "ZoneNotFound", Message: "Declare a matching DNSZone and check the explicit zone name."}
	}
	if tie {
		return nil, Finding{Reason: "AmbiguousZone", Message: "Select a zone with spec.zone."}
	}
	return selected, Finding{}
}

// Build requires complete inventories. Proposals group by declared binding
// only. They neither assume provider identity nor authorize publication.
func Build(installationID string, zones []api.DNSZone, records []api.DNSRecord) Plan {
	out := Plan{Zones: map[string]Finding{}, Records: map[string]Finding{}, Sets: map[Key][]Member{}}
	ids := map[[2]string]int{}
	for _, z := range zones {
		if z.Spec.ZoneID != "" {
			ids[[2]string{z.Spec.Provider, z.Spec.ZoneID}]++
		}
	}
	byUID := make(map[string]*api.DNSZone)
	for i := range zones {
		z := &zones[i]
		byUID[string(z.UID)] = z
		f := disabled
		switch {
		case z.DeletionTimestamp != nil:
			f = terminating
		case len(validation.IsDNS1035Label(z.Name)) != 0 || !evidence.ValidDomain(z.Spec.Domain) ||
			!evidence.ValidProvider(z.Spec.Provider) || !strings.HasPrefix(z.Spec.Key, "opaque-") || len(validation.IsDNS1035Label(z.Spec.Key)) != 0:
			f = Finding{Reason: "InvalidZone", Message: "Check the zone name, canonical domain, provider identifier and opaque Key name."}
		case ids[[2]string{z.Spec.Provider, z.Spec.ZoneID}] > 1:
			f = conflict
		case !evidence.ValidInstallationID(installationID):
			f = missingID
		}
		out.Zones[z.Name] = f
	}

	blocked := map[Key]bool{}
	// A CNAME excludes other types at the same owner, even across declarations.
	type owner struct{ zoneUID, domain string }
	firstType := map[owner]string{}
	incompatible := map[owner]bool{}
	for _, r := range records {
		if r.DeletionTimestamp != nil {
			out.Records[r.Name] = terminating
			continue
		}
		z, issue := selectZone(zones, r.Spec)
		if z == nil {
			out.Records[r.Name] = issue
			continue
		}
		key := Key{string(z.UID), r.Spec.Domain, r.Spec.Type}
		o := owner{key.ZoneUID, key.Domain}
		if previous := firstType[o]; previous != "" && previous != key.Type && (previous == "CNAME" || key.Type == "CNAME") {
			incompatible[o] = true
		}
		firstType[o] = key.Type
		answers, err := evidence.CanonicalTargets(key.Type, []string{r.Spec.Value})
		if err != nil || len(validation.IsDNS1035Label(r.Name)) != 0 || !evidence.ValidOwner(key.Domain, key.Type) || key.Type == "CNAME" && (key.Domain == z.Spec.Domain || answers[0] == key.Domain+".") ||
			len(evidence.MarkerName(key.Domain, key.Type)) > 253 {
			out.Records[r.Name] = invalid
			blocked[key] = true
			continue
		}
		issue = out.Zones[z.Name]
		if issue.Reason != disabled.Reason && issue.Reason != missingID.Reason {
			if z.DeletionTimestamp != nil {
				issue = Finding{Reason: "ZoneTerminating", Message: "The selected zone is terminating. No fallback is allowed."}
			}
			out.Records[r.Name] = issue
			continue
		}
		out.Sets[key] = append(out.Sets[key], Member{r.Name, string(r.UID), r.Generation, answers[0]})
	}
	for key, members := range out.Sets {
		values := targets(members)
		if blocked[key] || incompatible[owner{key.ZoneUID, key.Domain}] || key.Type == "CNAME" && len(values) > 1 {
			for _, member := range members {
				out.Records[member.Name] = conflict
			}
			delete(out.Sets, key)
			continue
		}
		slices.SortFunc(members, func(a, b Member) int { return strings.Compare(a.UID, b.UID) })
		z := byUID[key.ZoneUID]
		f := out.Zones[z.Name]
		f.Proposal = &api.Proposal{Zone: z.Name, ZoneUID: key.ZoneUID, ZoneGeneration: z.Generation,
			Contributors: len(members), Targets: values}
		for _, member := range members {
			out.Records[member.Name] = f
		}
	}
	return out
}

func targets(members []Member) []string {
	values := make([]string, len(members))
	for i, m := range members {
		values[i] = m.Value
	}
	slices.Sort(values)
	return slices.Compact(values)
}
