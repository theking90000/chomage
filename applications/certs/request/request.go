// Package request validates the public Certificate declaration.
package request

import (
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"
)

// Valid checks the Secret name and DNS identifiers in a certificate request.
func Valid(secret string, hosts []string) bool {
	if len(validation.IsDNS1123Subdomain(secret)) != 0 || len(hosts) == 0 || len(hosts) > 100 {
		return false
	}
	seen := map[string]bool{}
	for _, host := range hosts {
		base := strings.TrimPrefix(host, "*.")
		if seen[host] || len(validation.IsDNS1123Subdomain(base)) != 0 || len("_acme-challenge."+base) > 253 {
			return false
		}
		for label := range strings.SplitSeq(base, ".") {
			if len(label) > 63 {
				return false
			}
		}
		seen[host] = true
	}
	return true
}
