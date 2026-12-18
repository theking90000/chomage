package maintenance

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"reflect"
	"slices"
	"strings"
)

// Talos's built-in preamble trusts these names. An external management
// uplink must never be one of them.
var trustedLinks = []string{"lo", "siderolink", "siderolinktun", "kubespan"}

func (cl client) network(ctx context.Context, f *Facts) error {
	m, p := cl.target, cl.target.Provisioning
	svc, err := cl.single(ctx, service, "maintenance")
	if err != nil {
		return err
	}
	ips, _ := svc["reachableAddresses"].([]any)
	if svc["listenAddress"] != ":50000" || svc["sideroLinkInterface"] != nil ||
		!slices.Contains(ips, any(m.Address)) {
		return fmt.Errorf("%w, direct maintenance listener", ErrUnsafe)
	}
	devices, err := cl.list(ctx, links)
	if err != nil {
		return err
	}
	link := devices[p.Link]
	index := number(link, "index")
	flags := strings.Split(text(link, "flags"), ",")
	if index <= 0 || link["type"] != "ether" || link["kind"] != "" || link["operationalState"] != "up" ||
		!slices.Contains(flags, "UP") || !slices.Contains(flags, "LOWER_UP") || link["hardwareAddr"] != m.Identity.MAC {
		return fmt.Errorf("%w, active management uplink", ErrIdentity)
	}
	for name, dev := range devices {
		if name == p.Link {
			continue
		}
		if dev["hardwareAddr"] == m.Identity.MAC || number(dev, "index") == index || name != "lo" && slices.Contains(trustedLinks, name) {
			return fmt.Errorf("%w, duplicate or trusted virtual uplink", ErrUnsafe)
		}
	}
	f.Link = p.Link
	f.Identity.MAC = text(link, "hardwareAddr")
	ipsByID, err := cl.list(ctx, addresses)
	if err != nil {
		return err
	}
	for _, s := range ipsByID {
		prefix, e := netip.ParsePrefix(text(s, "address"))
		if e != nil {
			return fmt.Errorf("%w, invalid address status", ErrObservation)
		}
		if prefix.Addr().String() != m.Address {
			continue
		}
		if f.Address != "" || prefix.Bits() < 1 || s["family"] != "inet4" || s["scope"] != "global" ||
			number(s, "linkIndex") != index || s["linkName"] != p.Link {
			return fmt.Errorf("%w, management address or uplink", ErrIdentity)
		}
		if _, ok := s["flags"].(string); !ok {
			return ErrObservation
		}
		for flag := range strings.SplitSeq(text(s, "flags"), ",") {
			if flag == "tentative" || flag == "deprecated" || flag == "dadfailed" {
				return ErrUnsafe
			}
		}
		f.Address, f.PrefixLength = prefix.Addr().String(), prefix.Bits()
	}
	if f.Address == "" {
		return fmt.Errorf("%w, missing management address", ErrIdentity)
	}
	table, err := cl.list(ctx, routes)
	if err != nil {
		return err
	}
	for _, r := range table {
		if r["family"] != "inet4" || r["table"] != "main" {
			continue
		}
		dst, ok := r["dst"].(string)
		if !ok {
			return ErrObservation
		}
		// The zero netip.Prefix used for an omitted RTM destination
		// marshals to an empty string. Some routes carry an explicit /0.
		if dst != "" && dst != "0.0.0.0/0" {
			continue
		}
		gateway, e := netip.ParseAddr(text(r, "gateway"))
		if e != nil || !gateway.Is4() || (!gateway.IsGlobalUnicast() && !gateway.IsLinkLocalUnicast()) ||
			gateway.String() == m.Address || r["outLinkName"] != p.Link || number(r, "outLinkIndex") != index ||
			r["type"] != "unicast" || r["nextHops"] != nil || f.Gateway != "" {
			return fmt.Errorf("%w, ambiguous or invalid default gateway", ErrUnsafe)
		}
		f.Gateway = gateway.String()
	}
	if f.Gateway == "" {
		return fmt.Errorf("%w, missing default gateway", ErrObservation)
	}
	rules, err := cl.list(ctx, chains)
	if err != nil {
		return err
	}
	for name, chain := range rules {
		if name != "ingress" && (name != "prerouting" || chain["hook"] != "prerouting") {
			return fmt.Errorf("%w, unexpected packet filter", ErrUnsafe)
		}
	}
	if !expectedIngress(rules["ingress"], p.AdminIPv4) {
		return fmt.Errorf("%w, maintenance ingress rules", ErrUnsafe)
	}
	f.AdminIPv4 = p.AdminIPv4
	return nil
}

// Match v1.14.8's block-default ingress preamble plus exactly one operator
// rule. Looking only for an allow rule would miss a wider earlier accept,
// inverted source selectors and additional port ranges.
func expectedIngress(chain object, admin string) bool {
	// Mangle + 10 is rendered using the generated enum's fallback name.
	if chain["type"] != "filter" || chain["hook"] != "input" || chain["policy"] != "drop" ||
		chain["priority"] != "NfTablesChainPriority(-140)" {
		return false
	}
	rules := []any{
		object{"matchIIfName": object{"interfaceName": []any{"lo", "siderolink", "siderolinktun", "kubespan"}, "operator": "=="},
			"anonymousCounter": true, "verdict": "accept"},
		object{"matchConntrackState": object{"states": []any{"established", "related"}},
			"anonymousCounter": true, "verdict": "accept"},
		object{"matchConntrackState": object{"states": []any{"invalid"}}, "anonymousCounter": true, "verdict": "drop"},
		object{"matchLayer4": object{"protocol": "icmp", "matchICMPType": object{"types": []any{json.Number("13"), json.Number("14"), json.Number("17"), json.Number("18")}}},
			"anonymousCounter": true, "verdict": "drop"},
	}
	for _, proto := range []string{"icmp", "icmpv6"} {
		rules = append(rules, object{"matchLayer4": object{"protocol": proto}, "matchLimit": object{"packetRatePerSecond": json.Number("5")},
			"anonymousCounter": true, "verdict": "accept"})
	}
	port := json.Number("50000")
	rules = append(rules, object{"matchSourceAddress": object{"includeSubnets": []any{admin}},
		"matchLayer4":      object{"protocol": "tcp", "matchDestinationPort": object{"ranges": []any{object{"lo": port, "hi": port}}}},
		"anonymousCounter": true, "verdict": "accept"})
	return reflect.DeepEqual(chain["rules"], rules)
}
