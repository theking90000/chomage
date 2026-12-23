package evidence

import (
	"errors"
	"net/netip"
	"regexp"
	"slices"
	"strings"

	"github.com/miekg/dns"
)

const segment = `"([^"\\\r\n]|\\([^0-9\r\n]|[01][0-9]{2}|2[0-4][0-9]|25[0-5]))*"`

var (
	errData = errors.New("invalid DNS record data")
	// Only quoted character strings may use zone-file syntax. Never parse an
	// additional RR, directive or comment from a declaration.
	quotedTXT = regexp.MustCompile(`^` + segment + `([ \t]+` + segment + `)*$`)
)

func ValidProvider(provider string) bool {
	return label.MatchString(provider) || ValidDomain(provider)
}

func ValidOwner(name, kind string) bool {
	if len(name) > 253 || strings.HasPrefix(name, "_chomage-") {
		return false
	}
	if kind != "SRV" && kind != "TXT" {
		return ValidDomain(name)
	}
	labels := strings.Split(name, ".")
	if kind == "SRV" && (len(labels) < 3 || !strings.HasPrefix(labels[0], "_") || !strings.HasPrefix(labels[1], "_")) {
		return false
	}
	for _, part := range labels {
		if len(part) > 63 || !label.MatchString(strings.TrimPrefix(part, "_")) {
			return false
		}
	}
	return len(labels) > 1
}

func CanonicalTargets(kind string, values []string) ([]string, error) {
	switch kind {
	case "A", "AAAA", "CNAME", "TXT", "SRV":
	default:
		return nil, errData
	}
	answers := make([]string, len(values))
	for i, value := range values {
		answer, err := canonicalValue(kind, value)
		if err != nil {
			return nil, err
		}
		answers[i] = answer
	}
	slices.Sort(answers)
	answers = slices.Compact(answers)
	if kind == "CNAME" && len(answers) > 1 {
		return nil, errData
	}
	return answers, nil
}

func canonicalValue(kind, value string) (string, error) {
	if value == "" {
		return "", errData
	}
	switch kind {
	case "A", "AAAA":
		ip, err := netip.ParseAddr(value)
		if err != nil || ip.Is4In6() || ip.Zone() != "" || ip.Is4() != (kind == "A") {
			return "", errData
		}
		return ip.String(), nil
	case "TXT":
		if value[0] != '"' {
			// Split before escaping so the limit counts wire octets.
			var txt dns.TXT
			for len(value) > 0 {
				n := min(255, len(value))
				txt.Txt = append(txt.Txt, strings.ReplaceAll(value[:n], `\`, `\\`))
				value = value[n:]
			}
			return strings.TrimPrefix(txt.String(), txt.Hdr.String()), nil
		}
		if !quotedTXT.MatchString(value) {
			return "", errData
		}
	case "CNAME", "SRV":
		if strings.ContainsAny(value, "\r\n") {
			return "", errData
		}
		parts := strings.Fields(value)
		if kind == "CNAME" && len(parts) != 1 || kind == "SRV" && len(parts) != 4 {
			return "", errData
		}
		target := parts[len(parts)-1]
		if kind != "SRV" || target != "." {
			if !strings.HasSuffix(target, ".") || !ValidDomain(strings.ToLower(strings.TrimSuffix(target, "."))) {
				return "", errData
			}
		}
		value = strings.ToLower(strings.Join(parts, " "))
	}
	rr, err := dns.NewRR(". 0 IN " + kind + " " + value)
	if err != nil || rr == nil {
		return "", errData
	}
	return strings.TrimPrefix(rr.String(), rr.Header().String()), nil
}
