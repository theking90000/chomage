package cloudflare

import (
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/theking90000/chomage/applications/dns/evidence"
)

var (
	errOwnership = errors.New("missing, orphaned or conflicting ownership marker")
	errAnswers   = errors.New("provider answers differ from the expected DNS-only set")
)

// Verify checks the entire owned inventory. Empty target slices are explicit
// absence checks. The matching TXT and every answer must both be absent.
func (s Snapshot) Verify(z evidence.Zone, expected []evidence.Set, now time.Time) error {
	if z != s.zone || s.rows == nil || now.Before(s.started) || !now.Before(s.Expires()) {
		return errStale
	}
	sets, err := z.Index(expected)
	if err != nil {
		return err
	}

	owners := map[string]bool{}
	aliases := map[string]bool{}
	markers := map[string]string{}
	for _, set := range sets {
		owners[set.Domain] = true
		if len(set.Targets) > 0 {
			if set.Type == "CNAME" {
				aliases[set.Domain] = true
			}
			markers[evidence.MarkerName(set.Domain, set.Type)] = z.MarkerValue(set.Domain, set.Type)
		}
	}

	actual := map[string][]string{}
	for _, row := range s.rows {
		// Reject the whole reserved prefix on collision, including any legacy
		// markers. Never select one of several TXT answers by list order.
		if strings.HasPrefix(row.Name, "_chomage-") || row.Type == "TXT" && strings.Contains(row.Content, "external-dns/owner="+z.OwnerID()) {
			value, wanted := markers[row.Name]
			if !wanted || row.Type != "TXT" || row.Content != value || row.Proxied != nil && *row.Proxied {
				return errOwnership
			}
			delete(markers, row.Name)
			continue
		}
		if !owners[row.Name] {
			continue
		}
		if (row.Type == "CNAME") != aliases[row.Name] || row.Type == "DNAME" {
			return errAnswers
		}
		key := z.ChildName(row.Name, row.Type)
		if set, ok := sets[key]; ok {
			if row.Name != set.Domain || row.Type != set.Type || row.Proxied == nil || *row.Proxied || row.PrivateRouting {
				return errAnswers
			}
			value := row.Content
			switch row.Type {
			case "CNAME", "SRV":
				// The provider may omit the root dot on an absolute target.
				if value == "" {
					return errAnswers
				}
				if !strings.HasSuffix(value, ".") {
					value += "."
				}
			case "TXT":
				// Unquoted provider text cannot establish exact segment boundaries.
				if !strings.HasPrefix(value, `"`) {
					return errAnswers
				}
			}
			actual[key] = append(actual[key], value)
		}
	}
	if len(markers) != 0 {
		return errOwnership
	}
	for key, set := range sets {
		answers, err := evidence.CanonicalTargets(set.Type, actual[key])
		if err != nil || len(answers) != len(actual[key]) || !slices.Equal(answers, set.Targets) {
			return errAnswers
		}
	}
	return nil
}
