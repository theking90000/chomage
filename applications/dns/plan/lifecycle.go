package plan

import (
	"slices"
	"time"

	"github.com/theking90000/chomage/applications/dns/api"
	"github.com/theking90000/chomage/applications/dns/evidence"
)

// Snapshot is the input a trusted observer would have to provide for one
// complete comparison. The running operator has no such authority. This is
// neither a public resource nor data that a declaration or status can supply.
type Snapshot struct {
	ValidUntil time.Time
	Bindings   map[string]Binding  // verified by live zone UID
	Sources    map[Key]Source      // protected DNSEndpoints, including retiring ones
	Owned      map[Key]Observation // exact answers and marker, [] for verified absence of both
}

// Observation binds the provider comparison to the exact source revision.
// Leave both identifiers empty only for a confirmed absent source.
type Observation struct {
	UID, Version string
	Targets      []string
}

type Binding struct {
	Generation int64
	Zone       evidence.Zone
}

type Source struct {
	Namespace, Name, UID, Version string
	Active, Retiring              []Member
}

// Difference describes at most one conditional change. A new comparison is
// required after any result. No writer consumes these differences.
type Difference struct {
	Action           string
	UID, Version     string
	Key              Key
	Active, Retiring []Member
}

// Compare requires a complete, approved inventory including every previous
// target and any surviving ownership markers. There is deliberately no
// fallback from missing evidence to an empty inventory.
func Compare(installationID string, zones []api.DNSZone, records []api.DNSRecord, observed Snapshot, now time.Time) Difference {
	blocked := Difference{Action: "Blocked"}
	if !now.Before(observed.ValidUntil) || zones == nil || records == nil ||
		observed.Sources == nil || observed.Owned == nil || len(observed.Bindings) != len(zones) {
		return blocked
	}
	p := Build(installationID, zones, records)
	ids := map[[3]string]bool{}
	for _, z := range zones {
		b, ok := observed.Bindings[string(z.UID)]
		id := [3]string{b.Zone.Provider, b.Zone.AccountID, b.Zone.ZoneID}
		if !ok || z.UID == "" || z.DeletionTimestamp == nil && p.Zones[z.Name].Reason != disabled.Reason || b.Generation != z.Generation || b.Zone.Validate() != nil ||
			b.Zone.Provider != z.Spec.Provider || b.Zone.InstallationID != installationID || b.Zone.Domain != z.Spec.Domain || ids[id] ||
			z.Spec.ZoneID != "" && z.Spec.ZoneID != b.Zone.ZoneID {
			return blocked
		}
		ids[id] = true
	}

	live := map[string]api.DNSRecord{}
	for _, r := range records {
		if r.UID == "" || r.ResourceVersion == "" || r.DeletionTimestamp == nil && p.Records[r.Name].Proposal == nil {
			return blocked
		}
		live[r.Name] = r
	}
	for k, data := range observed.Owned {
		s, exists := observed.Sources[k]
		if data.Targets == nil || data.UID != s.UID || data.Version != s.Version || !exists && len(data.Targets) > 0 {
			return blocked
		}
	}
	for key, s := range observed.Sources {
		profile := observed.Bindings[key.ZoneUID].Zone
		data := observed.Owned[key].Targets
		if s.UID == "" || s.Version == "" || len(s.Active)+len(s.Retiring) == 0 || s.Name != profile.ChildName(key.Domain, key.Type) || s.Namespace != profile.Namespace() ||
			data == nil || !slices.Equal(data, targets(s.Active)) {
			return blocked
		}
		if _, err := profile.Index([]evidence.Set{{Domain: key.Domain, Type: key.Type, Targets: data}}); err != nil {
			return blocked
		}
		for _, m := range slices.Concat(s.Active, s.Retiring) {
			r, ok := live[m.Name]
			if !ok || m.UID != string(r.UID) || r.Generation < m.Generation || !protected(r) {
				return blocked
			}
			if r.DeletionTimestamp == nil && p.Records[r.Name].Proposal.ZoneUID != key.ZoneUID && r.Spec.Zone == "" {
				return blocked // never infer a change of destination
			}
		}
	}

	// Finalize every contributor before requesting any external effect.
	for _, r := range records {
		if r.DeletionTimestamp == nil && !protected(r) {
			return Difference{Action: "Protect", UID: string(r.UID), Version: r.ResourceVersion}
		}
	}
	// Establish new targets first. A surviving owned set with no source
	// requires recovery and cannot be adopted during normal reconciliation.
	for key, want := range p.Sets {
		if _, exists := observed.Sources[key]; !exists {
			if observed.Owned[key].Targets == nil {
				return blocked
			}
			return Difference{Action: "Create", Key: key, Active: want}
		}
	}
	waiting := false
	for key, s := range observed.Sources {
		want := p.Sets[key]
		d := Difference{Key: key, UID: s.UID, Version: s.Version, Active: want}
		switch {
		case !slices.Equal(s.Active, want):
			d.Action = "Replace"
			d.Retiring = slices.Clone(s.Retiring)
			for _, m := range s.Active {
				if slices.Contains(want, m) {
					continue
				}
				r := live[m.Name]
				if r.DeletionTimestamp == nil {
					destination := Key{p.Records[m.Name].Proposal.ZoneUID, r.Spec.Domain, r.Spec.Type}
					if destination != key && !slices.Equal(observed.Sources[destination].Active, p.Sets[destination]) {
						// Update the destination before dropping the old contribution.
						waiting = true
						d.Action = ""
						break
					}
				}
				d.Retiring = append(d.Retiring, m)
			}
			if d.Action != "" {
				return d
			}
		case len(want) == 0:
			// Already observed an empty source and exact provider absence.
			d.Action = "Delete"
			return d
		case len(s.Retiring) > 0:
			d.Action = "Acknowledge"
			return d
		}
	}
	if waiting {
		return blocked
	}
	// After an interruption the protected inventory still proves whether
	// the retiring UID is referenced anywhere.
	for _, r := range records {
		if r.DeletionTimestamp != nil && protected(r) {
			z, _ := selectZone(zones, r.Spec)
			if z == nil || observed.Owned[Key{string(z.UID), r.Spec.Domain, r.Spec.Type}].Targets == nil {
				return blocked
			}
			return Difference{Action: "Release", UID: string(r.UID), Version: r.ResourceVersion}
		}
	}
	return Difference{Action: "Converged"}
}

func protected(r api.DNSRecord) bool {
	return slices.Contains(r.Finalizers, "dns.chomage.dev/publication")
}
