package main

import (
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/theking90000/chomage/applications/edge/topology"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/external-dns/endpoint"
)

func (b *binding) resolveRecord(provider, kind, value string) {
	b.Reason = "InvalidRecord"
	switch kind {
	case "A", "AAAA":
		ip, err := netip.ParseAddr(value)
		if err != nil || ip.Zone() != "" || ip.Is4In6() || ip.Is4() != (kind == "A") {
			return
		}
		value = ip.String()
	case "TXT":
		// Route 53 and OVH expose TXT data in DNS presentation format.
		if provider == "aws" || provider == "ovh" || provider == "google" {
			value = strconv.Quote(value)
		}
	case "MX":
		switch provider {
		case "aws", "cloudflare", "google", "azure", "azure-dns", "azure-private-dns", "pdns":
		default:
			b.Reason = "UnsupportedRecord"
			return
		}
		if _, err := endpoint.NewMXRecord(value); err != nil {
			return
		}
	case "SRV":
		if _, err := endpoint.NewSRVRecord(value); err != nil {
			return
		}
	case "CNAME", "NS":
		if strings.ContainsAny(value, " \t\r\n") {
			return
		}
	default:
		b.Reason = "UnsupportedRecord"
		return
	}
	ep := endpoint.NewEndpoint(b.Name, kind, value)
	if ep == nil || ep.Targets[0] == "" {
		return
	}
	b.Desired = []record{{Type: kind, Value: ep.Targets[0]}}
	b.Reason = "Published"
}

// Edge v1 observations expire even when Kubernetes sends no new events.
func (b *binding) resolveEdge(edge *u.Unstructured, now time.Time) {
	b.Reason = "EdgeUnavailable"
	if edge == nil || edge.GetDeletionTimestamp() != nil {
		return
	}
	var state struct {
		Spec struct {
			Members []topology.Member `json:"members"`
		} `json:"spec"`
		Status struct {
			Members []topology.Observation `json:"members"`
		} `json:"status"`
	}
	if runtime.DefaultUnstructuredConverter.FromUnstructured(edge.Object, &state) != nil || state.Spec.Members == nil {
		return
	}
	fresh := map[string]record{}
	for _, o := range state.Status.Members {
		if o.Reason != "Resolved" || !o.Fresh(edge.GetGeneration(), now) {
			continue
		}
		ip, err := netip.ParseAddr(o.Address)
		if err != nil || !ip.IsGlobalUnicast() || ip.Is4In6() || ip.Zone() != "" {
			continue
		}
		kind := "AAAA"
		if ip.Is4() {
			kind = "A"
		}
		fresh[o.Machine] = record{Type: kind, Value: ip.String(), Machine: o.Machine}
	}
	b.Reason = "Published"
	for _, member := range state.Spec.Members {
		machine := member.Machine
		if r, ok := fresh[machine]; ok {
			b.Desired = append(b.Desired, r)
			continue
		}
		b.Reason = "PartialEdge"
		for _, r := range b.Previous {
			if r.Machine == machine {
				r.Held = true
				b.Desired = append(b.Desired, r)
			}
		}
	}
	// A raw contribution has no member to match. Hold it until the Edge
	// supplies its first usable address, without resurrecting missing data.
	if len(b.Desired) == 0 {
		for _, r := range b.Previous {
			if r.Machine == "" {
				b.Reason = "PartialEdge"
				r.Held = true
				b.Desired = append(b.Desired, r)
			}
		}
	}
}
