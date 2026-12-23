// Package evidence describes the DNS-only Cloudflare profile. Its public
// identifiers can survive a cluster replacement. They confer no authority.
package evidence

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/netip"
	"regexp"
	"slices"
	"strings"
)

// Zone identifies one verified hosted zone and one installation. Preserve the
// installation UUID in Git, independently of Kubernetes identities and tokens.
type Zone struct {
	InstallationID string `json:"installationID"`
	AccountID      string `json:"accountID"`
	ZoneID         string `json:"zoneID"`
	Domain         string `json:"domain"`
}

var (
	installation = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$")
	providerID   = regexp.MustCompile("^[0-9a-f]{32}$")
	label        = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")
)

func ValidDomain(name string) bool {
	if len(name) > 253 || !strings.Contains(name, ".") {
		return false
	}
	for part := range strings.SplitSeq(name, ".") {
		if !label.MatchString(part) {
			return false
		}
	}
	return true
}

func ValidInstallationID(id string) bool { return installation.MatchString(id) }

func (z Zone) Validate() error {
	if !ValidInstallationID(z.InstallationID) || !providerID.MatchString(z.AccountID) ||
		!providerID.MatchString(z.ZoneID) || !ValidDomain(z.Domain) {
		return errors.New("expected a lowercase installation UUIDv4, Cloudflare account and zone IDs and a canonical domain")
	}
	return nil
}

// Validate the zone and set before deriving identifiers. Use a short digest
// for DNS labels, and always compare the full identities at the point of use.
func (z Zone) digest(fields ...string) string {
	scope := []string{"dns.chomage.dev/v1", "cloudflare", z.InstallationID, z.AccountID, z.ZoneID, z.Domain}
	sum := sha256.Sum256([]byte(strings.Join(append(scope, fields...), "\x00")))
	return hex.EncodeToString(sum[:16])
}

func (z Zone) Namespace() string { return "chomage-dns-" + z.digest() }
func (z Zone) OwnerID() string   { return "chomage-" + z.digest() }

func (z Zone) ChildName(domain, recordType string) string {
	return "dns-" + z.digest(domain, recordType)
}

// ExternalDNS v0.23.0 uses the lower-case type in the prefix and labels the
// TXT value with the CRD source namespace and child name.
const TXTPrefix = "_chomage-%{record_type}."

func MarkerName(domain, recordType string) string {
	return strings.ReplaceAll(TXTPrefix, "%{record_type}", strings.ToLower(recordType)) + domain
}

func (z Zone) MarkerValue(domain, recordType string) string {
	return "\"heritage=external-dns,external-dns/owner=" + z.OwnerID() +
		",external-dns/resource=crd/" + z.Namespace() + "/" + z.ChildName(domain, recordType) + "\""
}

// Set describes one complete union. An explicit [] requests verification of
// absence. A missing targets field is never interpreted as a withdrawal.
type Set struct {
	Domain  string   `json:"dnsName"`
	Type    string   `json:"recordType"`
	Targets []string `json:"targets"`
}

// Index checks a complete comparison request and keys it by stable child name.
func (z Zone) Index(expected []Set) (map[string]Set, error) {
	if err := z.Validate(); err != nil {
		return nil, err
	}
	if len(expected) == 0 {
		return nil, errors.New("expected at least one set to verify")
	}
	out := make(map[string]Set, len(expected))
	for _, s := range expected {
		if !ValidDomain(s.Domain) || s.Domain != z.Domain && !strings.HasSuffix(s.Domain, "."+z.Domain) ||
			len(MarkerName(s.Domain, s.Type)) > 253 || s.Targets == nil {
			return nil, errors.New("invalid or out-of-zone record set")
		}
		answers, err := CanonicalTargets(s.Type, s.Targets)
		if err != nil {
			return nil, err
		}
		name := z.ChildName(s.Domain, s.Type)
		if _, exists := out[name]; exists {
			return nil, errors.New("expected one union per record set")
		}
		s.Targets = answers
		out[name] = s
	}
	return out, nil
}

func CanonicalTargets(recordType string, values []string) ([]string, error) {
	if recordType != "A" && recordType != "AAAA" {
		return nil, errors.New("only A and AAAA can be checked")
	}
	answers := make([]string, len(values))
	for i, value := range values {
		ip, err := netip.ParseAddr(value)
		if err != nil || ip.Is4In6() || ip.Zone() != "" || ip.Is4() != (recordType == "A") {
			return nil, errors.New("invalid address or address family")
		}
		answers[i] = ip.String()
	}
	slices.Sort(answers)
	return slices.Compact(answers), nil
}
