// Package reservation defines the StoragePool path contract. Each consumer
// owns only its annotation prefix and respects reservations by every owner.
package reservation

import "strings"

// Prefix keeps the original StoragePool annotation format. A consumer owns
// storage.chomage.dev or a subdomain of it, followed by its own opaque IDs.
func Prefix(owner string) string { return owner + "/path-" }

func Overlap(a, b string) bool {
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

// Conflict returns the annotation blocking a pool-relative directory.
// Ignore only the exact key being reconciled, never an entire owner.
func Conflict(annotations map[string]string, own, dir string) string {
	for k, v := range annotations {
		if k == own {
			continue
		}
		domain, id, ok := strings.Cut(k, "/path-")
		if !ok || id == "" || domain != "storage.chomage.dev" && !strings.HasSuffix(domain, ".storage.chomage.dev") {
			continue
		}
		if Overlap(v, dir) {
			return k
		}
	}
	return ""
}
