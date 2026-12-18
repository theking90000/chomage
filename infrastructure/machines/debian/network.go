package debian

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
)

type Link struct {
	Name         string  `json:"name"`
	Address      string  `json:"address"`
	PrefixLength int     `json:"prefixLength"`
	MAC          string  `json:"mac"`
	Gateway      string  `json:"gateway"`
	Routes       []Route `json:"routes"`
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
	State     string   `json:"operstate"`
	Flags     []string `json:"flags"`
	Addresses []struct {
		Family     string `json:"family"`
		Local      string `json:"local"`
		Prefix     *int   `json:"prefixlen"`
		Scope      string `json:"scope"`
		Tentative  bool   `json:"tentative"`
		Failed     bool   `json:"dadfailed"`
		Deprecated bool   `json:"deprecated"`
	} `json:"addr_info"`
}

type ipRoute struct {
	Device      string            `json:"dev"`
	Destination string            `json:"dst"`
	Gateway     string            `json:"gateway"`
	Source      string            `json:"prefsrc"`
	Metric      uint32            `json:"metric"`
	Flags       []string          `json:"flags"`
	Nexthops    []json.RawMessage `json:"nexthops"`
}

var interfaceName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,14}$`)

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
			if f.Link.Name != "" || t.Identity.MAC != "" && t.Identity.MAC != link.MAC {
				return fmt.Errorf("%w, active interface", ErrIdentity)
			}
			if ip.Family != family || ip.Prefix == nil || *ip.Prefix < 0 || *ip.Prefix > addr.BitLen() ||
				ip.Scope != "global" || ip.Tentative || ip.Failed || ip.Deprecated ||
				!interfaceName.MatchString(link.Name) || !validMAC(link.MAC) ||
				link.State != "UP" || !slices.Contains(link.Flags, "UP") || !slices.Contains(link.Flags, "LOWER_UP") {
				return fmt.Errorf("%w, address or interface is not active", ErrIncomplete)
			}
			f.Link = Link{Name: link.Name, Address: ip.Local, PrefixLength: *ip.Prefix, MAC: link.MAC}
			f.Identity.MAC = link.MAC
		}
	}
	if f.Link.Name == "" {
		return fmt.Errorf("%w, target address absent", ErrIdentity)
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

func (l *Link) routes(raw string, ipv6, required bool) error {
	var routes []ipRoute
	bad := fmt.Errorf("%w, invalid main-table route", ErrIncomplete)
	if json.Unmarshal([]byte(raw), &routes) != nil || routes == nil {
		return bad
	}
	for _, r := range routes {
		if required && len(r.Nexthops) != 0 && r.Destination == "default" {
			return fmt.Errorf("%w, multipath default route", ErrUnsupported)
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
			if r.Gateway == "" || l.Gateway != "" && l.Gateway != r.Gateway {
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
