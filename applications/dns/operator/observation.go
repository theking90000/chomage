package main

import (
	"crypto/sha256"
	"errors"
	"strings"

	"github.com/theking90000/chomage/applications/dns/operator/evidence"
	"github.com/theking90000/chomage/applications/dns/operator/plan"
)

var (
	errEvidence = errors.New("missing or stale provider observation")
	errConflict = errors.New("unverified provider ownership")
)

type observation struct {
	Zone       evidence.Zone
	Records    []evidence.Set
	revision   string
	credential [sha256.Size]byte
}

// Unknown markers can signal an incomplete restore. Never authorize a sync
// that removes surviving answers simply because their source is missing.
func (o observation) compare(keys map[plan.Key]bool, src map[plan.Key]plan.Source) (map[plan.Key]plan.Observation, error) {
	type rr struct{ name, kind string }
	sets := map[rr][]string{}
	markers := map[string]string{}
	aliases := map[string]string{}
	for _, set := range o.Records {
		k := rr{set.Domain, set.Type}
		if k.name == "" || k.kind == "" || len(set.Targets) == 0 || sets[k] != nil || k.name != o.Zone.Domain && !strings.HasSuffix(k.name, "."+o.Zone.Domain) {
			return nil, errEvidence
		}
		sets[k] = set.Targets
		if strings.HasPrefix(k.name, "_chomage-") {
			if k.kind != "TXT" || len(set.Targets) != 1 {
				return nil, errConflict
			}
			markers[k.name] = set.Targets[0]
		} else if k.kind == "TXT" {
			for _, txt := range set.Targets {
				if strings.Contains(txt, "external-dns/owner="+o.Zone.OwnerID()) {
					return nil, errConflict
				}
			}
		}
		if k.kind == "CNAME" || k.kind == "DNAME" {
			aliases[k.name] = k.kind
		}
	}
	result := map[plan.Key]plan.Observation{}
	for k := range keys {
		data := sets[rr{k.Domain, k.Type}]
		name := evidence.MarkerName(k.Domain, k.Type)
		marker, present := markers[name]
		if present != (len(data) > 0) || present && marker != o.Zone.MarkerValue(k.Domain, k.Type) {
			return nil, errConflict
		}
		delete(markers, name)
		// An incompatible replacement waits for the old owned source to
		// retire. Foreign data must still block the replacement.
		retiring := func(kind string) bool {
			old := plan.Key{ZoneUID: k.ZoneUID, Domain: k.Domain, Type: kind}
			return len(data) == 0 && src[k].UID == "" && keys[old] && src[old].UID != ""
		}
		if alias := aliases[k.Domain]; alias != "" && alias != k.Type && !retiring(alias) {
			return nil, errConflict
		}
		if k.Type == "CNAME" {
			for other := range sets {
				if other.name == k.Domain && other.kind != "CNAME" && !retiring(other.kind) {
					return nil, errConflict
				}
			}
		}
		for _, target := range data {
			if k.Type == "TXT" && !strings.HasPrefix(target, "\"") {
				return nil, errEvidence
			}
		}
		answers, err := evidence.CanonicalTargets(k.Type, data)
		if err != nil || len(answers) != len(data) {
			return nil, errEvidence
		}
		s := src[k]
		result[k] = plan.Observation{UID: s.UID, Version: s.Version, Targets: answers}
	}
	if len(markers) > 0 {
		return nil, errConflict
	}
	return result, nil
}
