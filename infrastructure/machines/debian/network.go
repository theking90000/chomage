package debian

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/networking"
)

type Link struct {
	Name         string       `json:"name"`
	Address      string       `json:"address"`
	PrefixLength int          `json:"prefixLength"`
	MAC          string       `json:"mac"`
	MTU          uint32       `json:"mtu"`
	Gateway      string       `json:"gateway"`
	Routes       []Route      `json:"routes"`
	StaticIPv4   bool         `json:"staticIPv4,omitempty"`
	Resolvers    []netip.Addr `json:"resolvers,omitempty"`
}

func (l Link) bootRoute() bool {
	gw, err := netip.ParseAddr(l.Gateway)
	if !uplink(l.Name) || l.PrefixLength < 1 || l.PrefixLength > 32 || err != nil || !gw.Is4() ||
		(!gw.IsGlobalUnicast() && !gw.IsLinkLocalUnicast()) || l.Gateway == l.Address {
		return false
	}
	found := false
	for _, route := range l.Routes {
		if route.Destination != "0.0.0.0/0" {
			continue
		}
		if found || route.Gateway != l.Gateway || route.Source != "" && route.Source != l.Address {
			return false
		}
		found = true
	}
	return found
}

// Route is a main-table route through the selected link. Destinations use
// CIDR notation, including default and host routes. IPv6 lifetimes, flags,
// next-hop IDs and metrics are transient and excluded.
type Route struct {
	Destination string `json:"destination"`
	Gateway     string `json:"gateway,omitempty"`
	Source      string `json:"source,omitempty"`
	Metric      uint32 `json:"metric,omitempty"`
	OnLink      bool   `json:"onLink,omitempty"`
}

type ipLink struct {
	Name      string   `json:"ifname"`
	MAC       string   `json:"address"`
	Permanent string   `json:"permaddr"`
	State     string   `json:"operstate"`
	MTU       uint32   `json:"mtu"`
	Flags     []string `json:"flags"`
	Addresses []struct {
		Family     string `json:"family"`
		Local      string `json:"local"`
		Prefix     *int   `json:"prefixlen"`
		Scope      string `json:"scope"`
		Tentative  bool   `json:"tentative"`
		Failed     bool   `json:"dadfailed"`
		Deprecated bool   `json:"deprecated"`
		Dynamic    bool   `json:"dynamic"`
	} `json:"addr_info"`
}

type ipRoute struct {
	Type        string            `json:"type"`
	Device      string            `json:"dev"`
	Destination string            `json:"dst"`
	Gateway     string            `json:"gateway"`
	Source      string            `json:"prefsrc"`
	Metric      uint32            `json:"metric"`
	Flags       []string          `json:"flags"`
	Protocol    string            `json:"protocol"`
	Nexthops    []json.RawMessage `json:"nexthops"`
}

var interfaceName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,14}$`)

// Talos v1.14.8 unconditionally trusts these interfaces before evaluating
// the early ingress policy. None may be the external management interface.
func uplink(name string) bool {
	return interfaceName.MatchString(name) && name != "lo" && name != "siderolink" && name != "siderolinktun" && name != "kubespan"
}

func (f *Facts) network(t Target, v sections) error {
	var links []ipLink
	addr, err := netip.ParseAddr(t.Address)
	if err != nil || json.Unmarshal([]byte(v["links"]), &links) != nil || len(links) == 0 {
		return fmt.Errorf("%w, network links", ErrIncomplete)
	}
	family := "inet"
	if addr.Is6() {
		family = "inet6"
	}
	for _, link := range links {
		for _, ip := range link.Addresses {
			if ip.Local != t.Address {
				continue
			}
			if f.Link.Name != "" || t.Identity.MAC != "" && t.Identity.MAC != link.MAC || t.Link != "" && t.Link != link.Name {
				return fmt.Errorf("%w, active interface", ErrIdentity)
			}
			if ip.Family != family || ip.Prefix == nil || *ip.Prefix < 1 || *ip.Prefix > addr.BitLen() ||
				ip.Scope != "global" || ip.Tentative || ip.Failed || ip.Deprecated ||
				!uplink(link.Name) || !coreapi.MAC(link.MAC) || link.Permanent != "" && link.Permanent != link.MAC ||
				link.State != "UP" || !slices.Contains(link.Flags, "UP") || !slices.Contains(link.Flags, "LOWER_UP") {
				return fmt.Errorf("%w, address or interface is not active", ErrIncomplete)
			}
			f.Link = Link{Name: link.Name, Address: ip.Local, PrefixLength: *ip.Prefix, MAC: link.MAC, MTU: link.MTU}
			if addr.Is4() {
				if err := f.Link.ipv4Method(v, ip.Dynamic); err != nil {
					return err
				}
			}
			f.Identity.MAC = link.MAC
		}
	}
	if f.Link.Name == "" {
		return fmt.Errorf("%w, target address absent", ErrIdentity)
	}
	matches := 0
	for _, link := range links {
		if link.Name == networking.UplinkAlias {
			return fmt.Errorf("%w, reserved Talos uplink alias already in use", ErrIdentity)
		}
		if link.Name == f.Link.Name || link.MAC == f.Link.MAC || link.Permanent == f.Link.MAC {
			matches++
		}
	}
	if matches != 1 {
		return fmt.Errorf("%w, ambiguous uplink", ErrIdentity)
	}
	if err = f.Link.routes(v["routes4"], false, addr.Is4()); err != nil {
		return err
	}
	if err = f.Link.routes(v["routes6"], true, addr.Is6()); err != nil {
		return err
	}
	if f.Link.Gateway == "" {
		return fmt.Errorf("%w, missing default gateway for target address", ErrIncomplete)
	}
	slices.SortFunc(f.Link.Routes, func(a, b Route) int {
		return cmp.Or(cmp.Compare(a.Destination, b.Destination), cmp.Compare(a.Gateway, b.Gateway), cmp.Compare(a.Source, b.Source), cmp.Compare(a.Metric, b.Metric))
	})
	return nil
}

// A permanent address alone does not establish a static assignment. Keep
// DHCP unless ifupdown explicitly declares the selected device static.
func (l *Link) ipv4Method(v sections, dynamic bool) error {
	var method string
	for line := range strings.SplitSeq(v["methods4"], "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0] != l.Name {
			continue
		}
		if len(fields) != 2 || method != "" {
			return fmt.Errorf("%w, ambiguous IPv4 method on the Debian uplink", ErrUnsupported)
		}
		method = fields[1]
	}
	if method != "static" {
		return nil
	}
	if dynamic {
		return fmt.Errorf("%w, static Debian uplink has a dynamic address", ErrUnsupported)
	}
	l.StaticIPv4 = true
	for _, raw := range strings.Fields(v["resolvers"]) {
		ip, err := netip.ParseAddr(raw)
		if err == nil && ip.Is4() && ip.IsGlobalUnicast() && ip.String() != l.Address && !slices.Contains(l.Resolvers, ip) {
			l.Resolvers = append(l.Resolvers, ip)
		}
	}
	if len(l.Resolvers) == 0 || len(l.Resolvers) > 8 {
		return fmt.Errorf("%w, static IPv4 requires one to eight non-local IPv4 nameservers in /etc/resolv.conf", ErrUnsupported)
	}
	return nil
}

func (l *Link) routes(raw string, ipv6, required bool) error {
	var routes []ipRoute
	bad := fmt.Errorf("%w, invalid main-table route", ErrIncomplete)
	if json.Unmarshal([]byte(raw), &routes) != nil || routes == nil {
		return bad
	}
	for _, r := range routes {
		if required && (r.Destination == "default" || r.Destination == "0.0.0.0/0" || r.Destination == "::/0") &&
			(r.Device != l.Name || len(r.Nexthops) != 0 || r.Type != "" && r.Type != "unicast" ||
				slices.Contains(r.Flags, "linkdown") || slices.Contains(r.Flags, "dead")) {
			return fmt.Errorf("%w, ambiguous or inactive default route", ErrUnsupported)
		}
		if r.Device != l.Name {
			continue
		}
		dst := r.Destination
		if dst == "default" {
			dst = "0.0.0.0/0"
			if ipv6 {
				dst = "::/0"
			}
		}
		prefix, err := netip.ParsePrefix(dst)
		if err != nil {
			host, err := netip.ParseAddr(dst)
			if err != nil || host.Zone() != "" {
				return bad
			}
			prefix = netip.PrefixFrom(host, host.BitLen())
		}
		if prefix.Addr().Is6() != ipv6 || prefix.Addr().Is4In6() || prefix != prefix.Masked() {
			return bad
		}
		for _, s := range []string{r.Source, r.Gateway} {
			if s == "" {
				continue
			}
			a, err := netip.ParseAddr(s)
			if err != nil || a.Zone() != "" || a.Is6() != ipv6 || a.Is4In6() || a.IsUnspecified() || a.IsMulticast() || a.IsLoopback() {
				return bad
			}
		}
		if required && prefix.Bits() == 0 {
			if l.StaticIPv4 && r.Protocol == "dhcp" {
				return fmt.Errorf("%w, static Debian uplink has a DHCP default route", ErrUnsupported)
			}
			if r.Gateway == "" || r.Gateway == l.Address || l.Gateway != "" || r.Source != "" && r.Source != l.Address {
				return fmt.Errorf("%w, ambiguous default route", ErrUnsupported)
			}
			l.Gateway = r.Gateway
		}
		route := Route{Destination: prefix.String(), Gateway: r.Gateway, Source: r.Source}
		if !ipv6 {
			route.Metric, route.OnLink = r.Metric, slices.Contains(r.Flags, "onlink")
		}
		l.Routes = append(l.Routes, route)
	}
	return nil
}
