package talosconfig

import (
	"encoding/base64"
	"errors"
	"maps"
	"net/netip"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/networking"
)

const firstNetworkRule = 12000
const maxNetworkDocs = 60

// Only wg0 participates in Kubernetes. Additional networks carry no
// recovery identity, cluster firewall grants, or CNI configuration.
func additionalNetworks(c instance.Config, host string, keys map[string][]byte) ([]object, error) {
	docs := clusterAccessRules(c, host)
	priority := firstNetworkRule
	rule := func(input, destination string, allow bool) {
		r := kind("RoutingRuleConfig", object{"name": strconv.Itoa(priority), "iifName": input, "dst": destination, "action": "prohibit", "table": "unspec"})
		if allow {
			r["table"] = "main"
			r["action"] = "unicast"
		}
		priority++
		docs = append(docs, r)
	}
	for _, id := range slices.Sorted(maps.Keys(c.Additional)) {
		t := c.Additional[id]
		node, ok := t.Peers[host]
		if !ok {
			continue
		}
		local := t.Members[node.Address]
		raw := keys[local.Key]
		key, err := networking.PublicKey(raw)
		if err != nil || key != node.PublicKey {
			return nil, errNetwork
		}
		plan, err := networking.Plan(t, host)
		if err != nil {
			return nil, err
		}
		link := t.LinkName()
		wg := wireFields(plan)
		if wg == nil {
			return nil, errNetwork
		}
		wg["name"], wg["up"], wg["mtu"] = link, true, networking.WireGuardMTU
		wg["addresses"] = []any{object{"address": node.Address + "/32"}}
		wg["privateKey"] = base64.StdEncoding.EncodeToString(raw)
		if len(plan.Peers) == 0 {
			delete(wg, "peers")
			delete(wg, "routes")
		}
		if plan.ListenPort == 0 {
			delete(wg, "listenPort")
		}
		docs = append(docs, kind("WireguardConfig", wg))
		if plan.ListenPort != 0 && len(plan.Peers) > 0 {
			udp := wireRule(plan)
			udp["name"] = "chomage-" + link
			docs = append(docs, udp)
		}

		// The kernel's local table still handles traffic to this host.
		// Forward only to this member's LANs and, for a relay, its peers.
		for _, dst := range local.Routes {
			rule(link, dst, true)
		}
		if local.Relay {
			for _, r := range plan.Routes {
				rule(link, r.Destination, true)
			}
		}
		rule(link, "0.0.0.0/0", false)
		// Keep backbone traffic out of the other VPN and all of its LANs.
		rule("wg0", t.Subnet, false)
		for _, ip := range slices.Sorted(maps.Keys(t.Members)) {
			for _, dst := range t.Members[ip].Routes {
				rule("wg0", dst, false)
			}
		}
	}
	if len(docs) > maxNetworkDocs {
		return nil, errors.New("too many Talos network documents for one machine")
	}
	return docs, nil
}

// Bind only the local private keys, checked against the public inventory.
func (r *Request) AttachNetworks(c instance.Config, host string, keys map[string][]byte) error {
	var err error
	r.additional, err = additionalNetworks(c, host, keys)
	return err
}

// Treat the reserved link, its forwarding guard and ingress rule as a
// unit. A name collision alone never authorizes removing a foreign link.
func additionalDocuments(before map[string]object) (map[string]bool, error) {
	conflict := errors.New("unrecognized secondary WireGuard configuration or routing priority conflict")
	guards := map[string]bool{}
	owned := map[string]bool{}
	for id, doc := range before {
		if doc["kind"] != "RoutingRuleConfig" {
			continue
		}
		n, e := strconv.Atoi(text(doc, "name"))
		if e != nil || n < firstNetworkRule || n >= firstNetworkRule+maxNetworkDocs {
			continue
		}
		link := text(doc, "iifName")
		dst, err := netip.ParsePrefix(text(doc, "dst"))
		allow := doc["action"] == "unicast" && doc["table"] == "main"
		block := doc["action"] == "prohibit" && doc["table"] == "unspec"
		if len(doc) != 7 || err != nil || !allow && !block || !networkplan.RoutedPrefix(dst) && !(block && networkplan.AdditionalLink(link) && doc["dst"] == "0.0.0.0/0") {
			return nil, conflict
		}
		if link == "wg0" {
			if !block {
				return nil, conflict
			}
		} else if !networkplan.AdditionalLink(link) || before["WireguardConfig/"+link] == nil {
			return nil, conflict
		} else if doc["action"] == "prohibit" && doc["dst"] == "0.0.0.0/0" {
			guards[link] = true
		}
		owned[id] = true
	}
	for i := 0; i < len(owned); i++ {
		if !owned["RoutingRuleConfig/"+strconv.Itoa(firstNetworkRule+i)] {
			return nil, conflict
		}
	}
	if len(owned) > 0 && len(guards) == 0 {
		return nil, conflict
	}
	for id, doc := range before {
		link := text(doc, "name")
		switch doc["kind"] {
		case "NetworkRuleConfig":
			link = strings.TrimPrefix(link, "chomage-")
			port := number(before["WireguardConfig/"+link], "listenPort")
			if networkplan.AdditionalLink(link) && (id != "NetworkRuleConfig/chomage-"+link || !reflect.DeepEqual(doc["portSelector"], object{"protocol": "udp", "ports": []any{port}})) {
				return nil, conflict
			}
		case "WireguardConfig":
			if networkplan.AdditionalLink(link) && !only(doc, "apiVersion", "kind", "name", "up", "mtu", "addresses", "routes", "privateKey", "listenPort", "peers") {
				return nil, conflict
			}
		default:
			continue
		}
		if networkplan.AdditionalLink(link) {
			if !guards[link] {
				return nil, conflict
			}
			owned[id] = true
		}
	}

	if err := ownedAccessRules(before, owned); err != nil {
		return nil, err
	}
	return owned, nil
}
