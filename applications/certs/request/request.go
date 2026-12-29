// Package request validates the public Certificate declaration.
package request

import (
	"strings"

	"github.com/theking90000/chomage/applications/dns/names"
	"k8s.io/apimachinery/pkg/util/validation"
)

// Zone returns the single most-specific declared zone, or a status reason.
func Zone(secret string, hosts []string, domains map[string]bool) (string, string) {
	if len(validation.IsDNS1123Subdomain(secret)) != 0 || len(hosts) == 0 || len(hosts) > 100 {
		return "", "InvalidCertificate"
	}
	seen := map[string]bool{}
	zone := ""
	for _, host := range hosts {
		base := strings.TrimPrefix(host, "*.")
		if seen[host] || len(validation.IsDNS1123Subdomain(base)) != 0 || len("_acme-challenge."+base) > 253 {
			return "", "InvalidCertificate"
		}
		for label := range strings.SplitSeq(base, ".") {
			if len(label) > 63 {
				return "", "InvalidCertificate"
			}
		}
		seen[host] = true
		match := names.Domain(base, domains)
		if match == "" || !domains[match] {
			return "", "DomainUnavailable"
		}
		if zone != "" && match != zone {
			return "", "MultipleZones"
		}
		zone = match
	}
	return zone, ""
}
