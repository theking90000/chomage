package operator

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/theking90000/chomage/applications/dns/evidence"
	"github.com/theking90000/chomage/applications/dns/plan"
)

var (
	errEvidence = errors.New("missing or stale provider observation")
	errConflict = errors.New("unverified provider ownership")
)

type sourceRevision struct {
	Name    string `json:"name"`
	UID     string `json:"uid"`
	Version string `json:"resourceVersion"`
}
type permit struct {
	WriterUID   string           `json:"writerUID"`
	Generation  int64            `json:"generation"`
	KeyUID      string           `json:"keyUID"`
	KeyRevision string           `json:"keyRevision"`
	Revision    string           `json:"revision"`
	Sources     []sourceRevision `json:"sources"`
	ValidUntil  time.Time        `json:"validUntil"`
}

// The restricted runtime supplies raw, normalized RRsets, including registry
// TXT records. DNS checks ownership and the union before authorizing a sync.
type observation struct {
	permit
	Zone       evidence.Zone  `json:"zone"`
	Complete   bool           `json:"complete"`
	ObservedAt time.Time      `json:"observedAt"`
	Records    []evidence.Set `json:"records"`
}

func observationFor(w *unstructured.Unstructured, b plan.Binding, src map[plan.Key]plan.Source, now time.Time) (observation, error) {
	var o observation
	raw, ok, err := unstructured.NestedMap(w.Object, "status", "observation")
	if err != nil || !ok {
		return o, errEvidence
	}
	data, err := json.Marshal(raw)
	if err != nil || json.Unmarshal(data, &o) != nil {
		return o, errEvidence
	}
	key, _, _ := unstructured.NestedString(w.Object, "status", "binding", "keyUID")
	rev, _, _ := unstructured.NestedString(w.Object, "status", "binding", "keyRevision")
	if !o.Complete || o.Zone != b.Zone || o.WriterUID != string(w.GetUID()) || o.Generation != w.GetGeneration() ||
		o.KeyUID != key || o.KeyRevision != rev || o.Revision == "" || o.Sources == nil || o.Records == nil ||
		o.ObservedAt.After(now) || !now.Before(o.ValidUntil) || o.ValidUntil.After(o.ObservedAt.Add(time.Minute)) || len(o.Sources) != len(src) {
		return o, errEvidence
	}
	expected := map[string]sourceRevision{}
	for _, s := range src {
		expected[s.Name] = sourceRevision{s.Name, s.UID, s.Version}
	}
	for _, r := range o.Sources {
		if r.Name == "" || expected[r.Name] != r {
			return o, errEvidence
		}
		delete(expected, r.Name)
	}
	if b.ValidUntil.Before(o.ValidUntil) {
		o.ValidUntil = b.ValidUntil
	}
	return o, nil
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

// Reconstruct missing children only for positively matched surviving sets
// and an explicit recovery approval for this exact external revision.
func recoverable(o observation, p plan.Plan, owned map[plan.Key]plan.Observation, src map[plan.Key]plan.Source, w *unstructured.Unstructured) bool {
	for k, obs := range owned {
		if _, ok := src[k]; ok || len(obs.Targets) == 0 {
			continue
		}
		approval, _, _ := unstructured.NestedString(w.Object, "status", "binding", "recoveryRevision")
		if approval != o.Revision || !slices.Equal(obs.Targets, plan.Targets(p.Sets[k])) {
			return false
		}
	}
	return true
}
