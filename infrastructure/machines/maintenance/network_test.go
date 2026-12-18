package maintenance

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/theking90000/chomage/infrastructure/networking"
)

func mainRoute(fields string) string {
	return record(routes, "lease-route", `{"family":"inet4","table":"main","protocol":"dhcp",`+fields+`}`)
}

func TestTunnelNetworkStopsInspectionAndDispatch(t *testing.T) {
	c, pin := tunnelRequest(t, false)
	for _, tc := range []struct {
		name, kind, before, after string
		want                      error
	}{
		{"small uplink", links, `"mtu":1500`, `"mtu":1479`, ErrUnsafe},
		{"missing MTU", links, `"mtu":1500,`, "", ErrObservation},
		{"fractional MTU", links, `"mtu":1500`, `"mtu":1500.0`, ErrObservation},
		{"overflow MTU", links, `"mtu":1500`, `"mtu":4294967296`, ErrObservation},
		{"secondary subnet", addresses, "", record(addresses, "other", `{"address":"10.69.42.1/15"}`), ErrUnsafe},
		{"secondary host", addresses, "", record(addresses, "other", `{"address":"10.244.0.4/32"}`), ErrUnsafe},
		{"point-to-point local IP", addresses, "", record(addresses, "other", `{"address":"198.51.100.1/32","local":"10.111.255.42"}`), ErrUnsafe},
		{"mapped IPv4", addresses, "", record(addresses, "other", `{"address":"::ffff:10.68.0.1/128"}`), ErrUnsafe},
		{"tunnel route", routes, "", mainRoute(`"dst":"10.68.0.0/24"`), ErrUnsafe},
		{"pod route", routes, "", mainRoute(`"dst":"10.244.123.0/24"`), ErrUnsafe},
		{"service route", routes, "", mainRoute(`"dst":"10.111.255.255/32"`), ErrUnsafe},
		{"wider route", routes, "", mainRoute(`"dst":"10.0.0.0/8"`), ErrUnsafe},
		{"default gateway", routes, `"gateway":"192.0.2.1"`, `"gateway":"10.68.0.1"`, ErrUnsafe},
		{"default source", routes, `"dst":""`, `"dst":"0.0.0.0/0","src":"10.96.0.4"`, ErrUnsafe},
		{"route gateway", routes, "", mainRoute(`"dst":"192.0.2.0/24","gateway":"10.244.0.1"`), ErrUnsafe},
		{"route source", routes, "", mainRoute(`"dst":"192.0.2.0/24","src":"10.68.0.7"`), ErrUnsafe},
		{"second next hop", routes, "", mainRoute(`"dst":"198.51.100.0/24","nextHops":[{"gateway":"192.0.2.1"},{"gateway":"10.108.0.1"}]`), ErrUnsafe},
		{"malformed destination", routes, "", mainRoute(`"dst":"UNPRINTABLE"`), ErrObservation},
		{"malformed gateway", routes, "", mainRoute(`"dst":"192.0.2.0/24","gateway":42`), ErrObservation},
		{"malformed source", routes, "", mainRoute(`"dst":"192.0.2.0/24","src":"10.68.0.1/32"`), ErrObservation},
		{"malformed next hops", routes, "", mainRoute(`"dst":"192.0.2.0/24","nextHops":{}`), ErrObservation},
		{"malformed hop", routes, "", mainRoute(`"dst":"192.0.2.0/24","nextHops":[null]`), ErrObservation},
		{"missing hop gateway", routes, "", mainRoute(`"dst":"192.0.2.0/24","nextHops":[{}]`), ErrObservation},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := fixture(t, pin)
			approval := s.review(c)
			if tc.before == "" {
				s.output[tc.kind] += tc.after
			} else {
				s.output[tc.kind] = strings.Replace(s.output[tc.kind], tc.before, tc.after, 1)
			}
			facts, err := inspect(t.Context(), c, pin, s.factory)
			if !errors.Is(err, tc.want) || facts != (Facts{}) || strings.Contains(err.Error(), private) {
				t.Fatal("unsafe or malformed tunnel preflight", err)
			}
			s.read = map[string]int{}
			err = apply(t.Context(), c, pin, []byte(private), s.factory, verify, approval)
			if !errors.Is(err, tc.want) || s.writes != 0 || s.verified != 0 {
				t.Fatal("unsafe final observation reached the reservation or dispatch", err)
			}
		})
	}
}

func TestWorkerSubnetCoversTunnel(t *testing.T) {
	c, pin := tunnelRequest(t, true)
	// The management address itself is outside all three ranges. Its
	// lease prefix can still capture the entire Tunnel subnet.
	n := *c.Tunnel
	n.Subnet = "192.168.11.0/24"
	for name, p := range n.Peers {
		p.Address = strings.Replace(p.Address, "10.68.0.", "192.168.11.", 1)
		n.Peers[name] = p
	}
	c.Tunnel = &n
	s := workerFixture(t, pin)
	approval := s.review(c)
	s.output[addresses] = strings.ReplaceAll(s.output[addresses], workerIP+"/32", workerIP+"/23")
	if err := apply(t.Context(), c, pin, []byte(private), s.factory, verifyJoin, approval); !errors.Is(err, ErrUnsafe) || s.writes != 0 || s.verified != 0 {
		t.Fatal("worker lease covered the Tunnel", err)
	}
}

func TestTunnelAcceptsOffLinkGatewayAndOrdinaryRoutes(t *testing.T) {
	c, pin := tunnelRequest(t, false)
	for _, dst := range []string{"", "0.0.0.0/0"} {
		s := fixture(t, pin)
		s.output[links] = strings.Replace(s.output[links], `"mtu":1500`, fmt.Sprintf(`"mtu":%d`, networking.MinimumIPv4MTU), 1)
		s.output[addresses] += record(addresses, "v6", `{"address":"2001:db8::1/64","family":"inet6"}`)
		s.output[routes] = strings.Replace(s.output[routes], `"dst":""`, `"dst":"`+dst+`","src":"192.0.2.10"`, 1)
		s.output[routes] += mainRoute(`"dst":"192.0.2.1/32","src":"","gateway":"","scope":"link"`) +
			record(routes, "v6", `{"family":"inet6","table":"main","dst":"::/0","gateway":"fe80::1"}`) +
			record(routes, "local", `{"family":"inet4","table":"local","dst":"10.68.0.1/32"}`) +
			record(routes, "ecmp", `{"family":"inet4","table":"main","dst":"198.51.100.0/24","nextHops":[{"gateway":"192.0.2.1"},{"gateway":"192.0.2.2"}]}`)
		approval := s.review(c)
		if approval.Facts.MTU != networking.MinimumIPv4MTU || approval.Facts.PrefixLength != 32 || approval.Facts.Gateway != "192.0.2.1" {
			t.Fatal("lost off-link gateway or link MTU")
		}
		if err := apply(t.Context(), c, pin, []byte(private), s.factory, verify, approval); err != nil || s.verified != 1 || s.writes != 1 {
			t.Fatal("valid Tunnel rejected", err)
		}
	}
}

func TestStandaloneRetainsExistingPreflight(t *testing.T) {
	c, pin := request(t)
	s := fixture(t, pin)
	s.output[links] = strings.Replace(s.output[links], `"mtu":1500,`, "", 1)
	s.output[routes] += mainRoute(`"dst":"10.68.0.0/24"`)
	approval := s.review(c)
	if approval.Facts.MTU != 0 {
		t.Fatal("standalone inspection changed")
	}
}
