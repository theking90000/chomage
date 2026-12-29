// Package topology defines Edge selection and observation semantics.
package topology

import (
	"errors"
	"net/netip"
	"time"

	"k8s.io/apimachinery/pkg/util/validation"
)

type Member struct {
	Machine   string `json:"machine"`
	Interface string `json:"interface,omitempty"`
	Family    string `json:"family,omitempty"`
	Address   string `json:"address,omitempty"`
	Subnet    string `json:"subnet,omitempty"`
}

func (m Member) Validate() error {
	if len(validation.IsDNS1123Subdomain(m.Machine)) != 0 {
		return errors.New("expected Kubernetes node name")
	}
	switch {
	case m.Interface != "" && m.Address == "" && m.Subnet == "" && (m.Family == "IPv4" || m.Family == "IPv6"):
		return nil
	case m.Address != "" && m.Subnet == "" && m.Interface == "" && m.Family == "":
		if a, err := netip.ParseAddr(m.Address); err == nil && a.IsGlobalUnicast() && !a.Is4In6() && a.Zone() == "" {
			return nil
		}
	case m.Subnet != "" && m.Address == "" && m.Interface == "" && m.Family == "":
		if p, err := netip.ParsePrefix(m.Subnet); err == nil && p == p.Masked() && !p.Addr().Is4In6() {
			return nil
		}
	}
	return errors.New("select one unicast address, canonical subnet, or interface with IPv4/IPv6 family")
}

type Local struct {
	Interface string
	Address   netip.Addr
}

type Observation struct {
	Machine    string `json:"machine"`
	Interface  string `json:"interface,omitempty"`
	Address    string `json:"address,omitempty"`
	Reason     string `json:"reason"`
	Generation int64  `json:"observedGeneration"`
	At         string `json:"observedAt"`
}

func (m Member) Resolve(local []Local, generation int64, now time.Time) Observation {
	o := Observation{Machine: m.Machine, Generation: generation, At: now.UTC().Format(time.RFC3339Nano), Reason: "NoMatch"}
	if m.Validate() != nil {
		o.Reason = "InvalidSelector"
		return o
	}
	prefix, _ := netip.ParsePrefix(m.Subnet)
	exact, _ := netip.ParseAddr(m.Address)
	for _, link := range local {
		ip := link.Address
		if !ip.IsGlobalUnicast() {
			continue
		}
		byInterface := m.Interface != "" && m.Interface == link.Interface && (m.Family == "IPv4") == ip.Is4()
		if ip != exact && !prefix.Contains(ip) && !byInterface {
			continue
		}
		if o.Address != "" {
			o.Address, o.Interface, o.Reason = "", "", "Ambiguous"
			return o
		}
		o.Address, o.Interface, o.Reason = ip.String(), link.Interface, "Resolved"
	}
	return o
}

// Fresh requires synchronized clocks. Consumers must also check spec membership.
func (o Observation) Fresh(generation int64, now time.Time) bool {
	at, err := time.Parse(time.RFC3339Nano, o.At)
	return err == nil && o.Generation == generation && !now.Before(at) && now.Sub(at) < 90*time.Second
}
