package plan

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/theking90000/chomage/applications/dns/api"
	"github.com/theking90000/chomage/applications/dns/operator/evidence"
)

// Snapshot contains verified, non-secret observations from one inventory pass.
type Snapshot struct {
	MissingSources bool         // a prior destination could not be inspected
	Recovery       map[Key]bool // reconstruction authorized, publication still unverified
	ValidUntil     time.Time
	Bindings       map[string]Binding  // verified by live zone UID
	Sources        map[Key]Source      // protected DNSEndpoints, including retiring ones
	Owned          map[Key]Observation // exact answers and marker, [] for verified absence of both
}

// Observation binds the provider comparison to the exact source revision.
// Leave both identifiers empty only for a confirmed absent source.
type Observation struct {
	UID, Version string
	Targets      []string
}

type Binding struct {
	ValidUntil time.Time
	Generation int64
	Zone       evidence.Zone
}

type Source struct {
	Namespace, Name, UID, Version string
	Active, Retiring              []Member
}

// Difference describes at most one conditional change. A new comparison is
// required after any result.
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
		observed.Sources == nil || observed.Owned == nil {
		return blocked
	}
	p := Build(installationID, zones, records)
	// Group an owner's competing claims and join both sides of any move via
	// the record's name. Keeping old and new UIDs together prevents adoption.
	type owner struct{ zone, domain string }
	names := map[owner][]string{}
	locations := map[string][]owner{}
	keys := map[owner]map[Key]bool{}
	attach := func(k Key, name string) {
		o := owner{k.ZoneUID, k.Domain}
		if keys[o] == nil {
			keys[o] = map[Key]bool{}
		}
		keys[o][k] = true
		names[o] = append(names[o], name)
		locations[name] = append(locations[name], o)
	}
	live := map[string]api.DNSRecord{}
	result := Difference{Action: "Converged"}
	for _, r := range records {
		if _, dup := live[r.Name]; dup {
			return blocked
		}
		live[r.Name] = r
		z := SelectedZone(zones, r)
		if z == nil {
			if r.DeletionTimestamp != nil && protected(r) {
				// A failed rename may have no destination. Find the record by
				// its prior source membership, even after the last child is gone.
				locations[r.Name] = nil
				continue
			}
			result = blocked
			continue
		}
		attach(Key{string(z.UID), r.Spec.Domain, r.Spec.Type}, r.Name)
	}
	incomplete := observed.MissingSources
	for key, src := range observed.Sources {
		data := observed.Owned[key]
		if data.UID != src.UID || data.Version != src.Version || data.Targets == nil {
			incomplete = true
		}
		if len(src.Active)+len(src.Retiring) == 0 {
			return blocked
		}
		for _, m := range slices.Concat(src.Active, src.Retiring) {
			attach(key, m.Name)
		}
	}
	unsafeZone := map[string]bool{}
	for k, data := range observed.Owned {
		if _, ok := observed.Sources[k]; ok {
			continue
		}
		if data.UID != "" || data.Version != "" || len(data.Targets) > 0 {
			incomplete = true
		}
		if len(data.Targets) > 0 && (!observed.Recovery[k] || !slices.Equal(data.Targets, Targets(p.Sets[k]))) {
			// Surviving provider data must first be reconciled with a complete
			// recovery inventory. A normal create must never adopt these records.
			unsafeZone[k.ZoneUID] = true
			result = blocked
		}
	}
	seen := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(locations)) {
		if seen[name] {
			continue
		}
		owners := map[owner]bool{}
		queue := []string{name}
		var members []api.DNSRecord
		for len(queue) > 0 {
			n := queue[0]
			queue = queue[1:]
			if seen[n] {
				continue
			}
			seen[n] = true
			members = append(members, live[n])
			for _, o := range locations[n] {
				if owners[o] {
					continue
				}
				owners[o] = true
				queue = append(queue, names[o]...)
			}
		}
		local := Snapshot{MissingSources: observed.MissingSources, Recovery: observed.Recovery, Bindings: map[string]Binding{}, Sources: map[Key]Source{}, Owned: map[Key]Observation{}}
		if len(owners) == 0 {
			local.MissingSources = incomplete
		}
		localPlan := p
		localPlan.Sets = map[Key][]Member{}
		for o := range owners {
			local.Bindings[o.zone] = observed.Bindings[o.zone]
			if unsafeZone[o.zone] {
				local.Bindings[o.zone] = Binding{}
			}
			for k := range keys[o] {
				if src, ok := observed.Sources[k]; ok {
					local.Sources[k] = src
				}
				if data, ok := observed.Owned[k]; ok {
					local.Owned[k] = data
				}
				if want, ok := p.Sets[k]; ok {
					localPlan.Sets[k] = want
				}
			}
		}
		slices.SortFunc(members, func(a, b api.DNSRecord) int { return strings.Compare(a.Name, b.Name) })
		d := compareGroup(members, local, localPlan, observed.Bindings, now)
		switch d.Action {
		case "Blocked":
			result = d
		case "Converged":
		default:
			return d
		}
	}
	return result
}

func (b Binding) Current(z api.DNSZone, installationID string, now time.Time) bool {
	return now.Before(b.ValidUntil) && b.Generation == z.Generation && b.Zone.Validate() == nil &&
		b.Zone.Provider == z.Spec.Provider && b.Zone.InstallationID == installationID && b.Zone.Domain == z.Spec.Domain &&
		(z.Spec.ZoneID == "" || z.Spec.ZoneID == b.Zone.ZoneID)
}

// A second declaration for the same apex requires two distinct,
// positively verified identities before either can publish.
func UniqueBinding(uid string, p Plan, bindings map[string]Binding, now time.Time) bool {
	if uid == "" {
		return false
	}
	b := bindings[uid]
	found := false
	for _, z := range p.zones {
		id := string(z.UID)
		if id == uid {
			if found || !b.Current(z, p.installationID, now) || z.DeletionTimestamp == nil && p.Zones[z.Name].Reason != pending.Reason {
				return false
			}
			found = true
			continue
		}
		if z.Spec.Provider != b.Zone.Provider {
			continue
		}
		other := bindings[id]
		if other.Zone.AccountID == b.Zone.AccountID && other.Zone.ZoneID == b.Zone.ZoneID || z.Spec.Domain == b.Zone.Domain && !other.Current(z, p.installationID, now) {
			return false
		}
	}
	return found
}

func sortedKeys[V any](m map[Key]V) []Key {
	return slices.SortedFunc(maps.Keys(m), func(a, b Key) int {
		if a.ZoneUID != b.ZoneUID {
			return strings.Compare(a.ZoneUID, b.ZoneUID)
		}
		if a.Domain != b.Domain {
			return strings.Compare(a.Domain, b.Domain)
		}
		return strings.Compare(a.Type, b.Type)
	})
}

func compareGroup(records []api.DNSRecord, observed Snapshot, p Plan, bindings map[string]Binding, now time.Time) Difference {
	blocked := Difference{Action: "Blocked"}
	for uid, b := range observed.Bindings {
		if b.Zone.ZoneID == "" || !UniqueBinding(uid, p, bindings, now) {
			return blocked
		}
	}
	live := map[string]api.DNSRecord{}
	for _, r := range records {
		if r.UID == "" || r.ResourceVersion == "" {
			return blocked
		}
		if r.DeletionTimestamp == nil && (p.Records[r.Name].Proposal == nil || ZoneChanged(r, p, observed) || observed.MissingSources && protected(r) && r.Spec.Zone == "") {
			return blocked
		}
		live[r.Name] = r
	}
	for k, data := range observed.Owned {
		s, exists := observed.Sources[k]
		if data.Targets == nil || data.UID != s.UID || data.Version != s.Version || !exists && len(data.Targets) > 0 && !observed.Recovery[k] {
			return blocked
		}
	}
	pending := map[Key]bool{}
	for key, s := range observed.Sources {
		profile := observed.Bindings[key.ZoneUID].Zone
		data := observed.Owned[key].Targets
		// A second edit can supersede an in-flight source. Replan its spec
		// without publishing an obsolete intermediate union. Only exact evidence
		// permits acknowledging, deleting or relying on it as a move destination.
		if !slices.Equal(data, Targets(s.Active)) {
			pending[key] = true
		}
		if s.UID == "" || s.Version == "" || len(s.Active)+len(s.Retiring) == 0 || s.Name != profile.ChildName(key.Domain, key.Type) || s.Namespace != profile.Namespace() ||
			data == nil && !observed.Recovery[key] {
			return blocked
		}
		if data == nil {
			// A staged source cannot authorize moves or withdrawal.
			pending[key] = true
		} else if _, err := profile.Index([]evidence.Set{{Domain: key.Domain, Type: key.Type, Targets: data}}); err != nil {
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
	sourceKeys := sortedKeys(observed.Sources)
	for _, key := range sortedKeys(p.Sets) {
		want := p.Sets[key]
		// A newly declared alias cannot coexist with an older address set,
		// even if its final contributor is already terminating.
		if slices.ContainsFunc(sourceKeys, func(old Key) bool {
			return old.ZoneUID == key.ZoneUID && old.Domain == key.Domain && old.Type != key.Type && (old.Type == "CNAME" || key.Type == "CNAME")
		}) {
			continue
		}
		if _, exists := observed.Sources[key]; !exists {
			if observed.Owned[key].Targets == nil && !observed.Recovery[key] {
				return blocked
			}
			return Difference{Action: "Create", Key: key, Active: want}
		}
	}
	for _, key := range sourceKeys {
		if observed.Owned[key].Targets == nil {
			return blocked
		}
	}
	waiting := len(pending) > 0
	for _, key := range sourceKeys {
		s := observed.Sources[key]
		want := p.Sets[key]
		d := Difference{Key: key, UID: s.UID, Version: s.Version, Active: want}
		switch {
		case !slices.Equal(s.Active, want):
			d.Action = "Replace"
			d.Active = slices.Clone(want)
			d.Retiring = slices.Clone(s.Retiring)
			for _, m := range s.Active {
				if slices.Contains(want, m) {
					continue
				}
				r := live[m.Name]
				if r.DeletionTimestamp == nil {
					destination := Key{p.Records[m.Name].Proposal.ZoneUID, r.Spec.Domain, r.Spec.Type}
					if destination != key && (pending[destination] || !slices.ContainsFunc(observed.Sources[destination].Active, func(current Member) bool {
						return current.UID == m.UID && current.Generation == r.Generation && slices.Contains(p.Sets[destination], current)
					})) {
						// During a swap, add incoming values while retaining each
						// outgoing contribution until its new publication is verified.
						waiting = true
						d.Active = append(d.Active, m)
						continue
					}
				}
				d.Retiring = append(d.Retiring, m)
			}
			slices.SortFunc(d.Active, func(a, b Member) int { return strings.Compare(a.UID, b.UID) })
			if key.Type == "CNAME" && len(Targets(d.Active)) > 1 {
				continue
			}
			if !slices.Equal(s.Active, d.Active) {
				return d
			}
		case pending[key]:
			continue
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
			z := SelectedZone(p.zones, r)
			if z == nil {
				// Without a selected zone, require fresh evidence for every
				// possible prior writer before releasing protection.
				if len(bindings) == 0 {
					return blocked
				}
				for _, prior := range p.zones {
					if !UniqueBinding(string(prior.UID), p, bindings, now) {
						return blocked
					}
				}
			}
			if observed.MissingSources || z != nil && observed.Owned[Key{string(z.UID), r.Spec.Domain, r.Spec.Type}].Targets == nil {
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

// ZoneChanged detects an implicit move even after a restart.
func ZoneChanged(r api.DNSRecord, p Plan, s Snapshot) bool {
	proposal := p.Records[r.Name].Proposal
	if r.Spec.Zone != "" || proposal == nil {
		return false
	}
	if r.Status.Zone != nil && r.Status.Zone.UID != proposal.ZoneUID {
		return true
	}
	for k, src := range s.Sources {
		if k.ZoneUID != proposal.ZoneUID && slices.ContainsFunc(slices.Concat(src.Active, src.Retiring), func(m Member) bool { return m.UID == string(r.UID) }) {
			return true
		}
	}
	return false
}

// Verified requires a current backend comparison for exactly this union,
// and no surviving reference to the record at any previous destination.
func Verified(r api.DNSRecord, p Plan, s Snapshot, now time.Time) bool {
	f := p.Records[r.Name]
	if f.Proposal == nil || f.Reason != pending.Reason || !protected(r) || r.DeletionTimestamp != nil || !now.Before(s.ValidUntil) {
		return false
	}
	key := Key{f.Proposal.ZoneUID, r.Spec.Domain, r.Spec.Type}
	if !UniqueBinding(key.ZoneUID, p, s.Bindings, now) {
		return false
	}
	src, obs, z := s.Sources[key], s.Owned[key], s.Bindings[key.ZoneUID].Zone
	if src.UID == "" || src.Version == "" || src.Namespace != z.Namespace() || src.Name != z.ChildName(key.Domain, key.Type) || len(src.Retiring) > 0 ||
		obs.UID != src.UID || obs.Version != src.Version || !slices.Equal(src.Active, p.Sets[key]) || !slices.Equal(obs.Targets, Targets(src.Active)) {
		return false
	}
	if !slices.ContainsFunc(src.Active, func(m Member) bool { return m.UID == string(r.UID) && m.Generation == r.Generation && m.Name == r.Name }) {
		return false
	}
	for k, observation := range s.Owned {
		if k.ZoneUID == key.ZoneUID && len(observation.Targets) > 0 && s.Sources[k].UID == "" {
			return false
		}
	}
	for k, other := range s.Sources {
		if k != key && slices.ContainsFunc(slices.Concat(other.Active, other.Retiring), func(m Member) bool { return m.Name == r.Name || m.UID == string(r.UID) }) {
			return false
		}
	}
	return true
}
