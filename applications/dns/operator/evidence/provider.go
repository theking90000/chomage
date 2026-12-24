package evidence

import (
	"context"
	"slices"
	"strings"

	"sigs.k8s.io/external-dns/endpoint"
	"sigs.k8s.io/external-dns/pkg/apis/externaldns"
	"sigs.k8s.io/external-dns/provider/factory"
)

// Check runs only inside the isolated writer Pod. Never send provider data
// or provider errors back to the operator.
func (z Zone) Check(ctx context.Context, args []string, sets, missing []Set, before bool) bool {
	cfg := externaldns.NewConfig()
	if z.Validate() != nil || cfg.ParseFlags(args) != nil || cfg.Provider != z.Provider || cfg.TXTOwnerID != z.OwnerID() || cfg.Namespace != z.Namespace() {
		return false
	}
	p, err := factory.Select(ctx, cfg, endpoint.NewDomainFilter([]string{z.Domain}))
	if err != nil {
		return false
	}
	records, err := p.Records(ctx)
	return err == nil && z.matches(records, sets, missing, before)
}

func (z Zone) matches(records []*endpoint.Endpoint, sets, missing []Set, before bool) bool {
	type key struct{ domain, kind string }
	answers := map[key][]string{}
	markers := map[string]bool{}
	expected := map[string]string{}
	for _, s := range slices.Concat(sets, missing) {
		expected[MarkerName(s.Domain, s.Type)] = "crd/" + z.Namespace() + "/" + z.ChildName(s.Domain, s.Type)
	}
	for _, r := range records {
		if r == nil {
			return false
		}
		name := strings.TrimSuffix(strings.ToLower(r.DNSName), ".")
		if name != z.Domain && !strings.HasSuffix(name, "."+z.Domain) {
			continue
		}
		if r.RecordType == "TXT" {
			resource, reserved := expected[name]
			for _, target := range r.Targets {
				labels, err := endpoint.NewLabelsFromStringPlain(target)
				owned := err == nil && labels[endpoint.OwnerLabelKey] == z.OwnerID()
				// An orphaned registry marker must never be treated as a withdrawal.
				if owned != reserved || reserved && (markers[name] || labels[endpoint.ResourceLabelKey] != resource || r.SetIdentifier != "") {
					return false
				}
				if reserved {
					markers[name] = true
				}
			}
			if reserved {
				if len(r.Targets) != 1 {
					return false
				}
				continue
			}
		}
		k := key{name, r.RecordType}
		if len(r.Targets) == 0 {
			return false
		}
		for _, v := range r.Targets {
			if (r.RecordType == "CNAME" || r.RecordType == "SRV") && !strings.HasSuffix(v, ".") {
				v += "."
			}
			answers[k] = append(answers[k], v)
		}
	}
	check := func(s Set, allowAbsent, allowDrift bool) bool {
		current := answers[key{s.Domain, s.Type}]
		marked := markers[MarkerName(s.Domain, s.Type)]
		if len(current) == 0 {
			return !marked && (allowAbsent || len(s.Targets) == 0)
		}
		if !marked {
			return false
		}
		if allowDrift {
			return true
		}
		actual, err := CanonicalTargets(s.Type, current)
		return err == nil && slices.Equal(actual, s.Targets)
	}
	// Staged children may have no answers yet. Until all sources exist,
	// this result can authorize reconstruction only.
	reconstructing := slices.ContainsFunc(missing, func(s Set) bool { return len(s.Targets) > 0 })
	for _, s := range sets {
		if !check(s, before || reconstructing, before || reconstructing) {
			return false
		}
	}
	for _, s := range missing {
		if !check(s, true, false) {
			return false
		}
	}
	return true
}
