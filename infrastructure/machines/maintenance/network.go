package maintenance

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/netip"
	"reflect"
	"slices"
	"strings"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/networking"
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
	if cl.tunnel != nil {
		mtu := number(link, "mtu")
		if mtu < 0 || mtu > math.MaxUint32 {
			return fmt.Errorf("%w, physical uplink MTU", ErrObservation)
		}
		if mtu < networking.MinimumIPv4MTU {
			return fmt.Errorf("%w, physical uplink MTU below %d", ErrUnsafe, networking.MinimumIPv4MTU)
		}
		f.MTU = uint32(mtu)
	}
	ipsByID, err := cl.list(ctx, addresses)
	if err != nil {
		return err
	}
	for _, s := range ipsByID {
		prefix, e := netip.ParsePrefix(text(s, "address"))
		if e != nil {
			return fmt.Errorf("%w, invalid address status", ErrObservation)
		}
		// Check every connected address range, including secondary NICs.
		// Point-to-point links can publish a distinct local address.
		if cl.tunnel != nil {
			if cl.tunnel.Overlaps(prefix) {
				return fmt.Errorf("%w, observed address overlaps cluster networking", ErrUnsafe)
			}
			if err := checkObservedIP(cl.tunnel, s, "local"); err != nil {
				return err
			}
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
		if dst == "0.0.0.0/0" {
			dst = ""
		}
		if cl.tunnel != nil {
			if err := checkTunnelRoute(cl.tunnel, r, dst); err != nil {
				return err
			}
		}
		if dst != "" {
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

// RouteStatus uses plain IPs for src and gateway. The zero netip.Addr
// serializes as an empty string. IPv6 cannot overlap these IPv4 networks.
func checkObservedIP(t *intent.Tunnel, item object, key string) error {
	if v, present := item[key]; !present || v == "" {
		return nil
	}
	ip, err := netip.ParseAddr(text(item, key))
	if err != nil {
		return fmt.Errorf("%w, invalid network address", ErrObservation)
	}
	if t.Overlaps(netip.PrefixFrom(ip, ip.BitLen())) {
		return fmt.Errorf("%w, observed address overlaps cluster networking", ErrUnsafe)
	}
	return nil
}

// Only the destination of a default route is exempt. Main-table routes
// can be connected, DHCP-supplied, or learned by another protocol.
func checkTunnelRoute(t *intent.Tunnel, r object, dst string) error {
	if dst != "" {
		prefix, err := netip.ParsePrefix(dst)
		if err != nil || !prefix.Addr().Is4() || prefix.Bits() == 0 {
			return fmt.Errorf("%w, invalid IPv4 route prefix", ErrObservation)
		}
		if t.Overlaps(prefix) {
			return fmt.Errorf("%w, main route overlaps cluster networking", ErrUnsafe)
		}
	}
	for _, field := range []string{"src", "gateway"} {
		if err := checkObservedIP(t, r, field); err != nil {
			return err
		}
	}
	if raw, present := r["nextHops"]; present {
		hops, ok := raw.([]any)
		if !ok {
			return ErrObservation
		}
		for _, raw := range hops {
			hop, ok := raw.(object)
			if !ok || hop["gateway"] == nil {
				return ErrObservation
			}
			if err := checkObservedIP(t, hop, "gateway"); err != nil {
				return err
			}
		}
	}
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
