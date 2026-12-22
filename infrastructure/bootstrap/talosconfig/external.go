package talosconfig

import (
	"encoding/base64"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/networking"
)

var errExternal = errors.New("wg0 configuration differs from verified WireGuard peers or routes, refusing to modify it")

const (
	wgID  = "WireguardConfig/wg0"
	udpID = "NetworkRuleConfig/chomage-wireguard"
)

// Use the same Talos field encoding as initial generation. The kernel
// reports peers and routes in arbitrary order.
func wireFields(plan networking.WireGuard) object {
	var fields object
	raw, err := yaml.Marshal(plan)
	if err != nil || yaml.Unmarshal(raw, &fields) != nil {
		return nil
	}
	return fields
}

func matchesWireGuard(wg object, plan networking.WireGuard) bool {
	fields := wireFields(plan)
	if fields == nil || number(wg, "listenPort") != int(plan.ListenPort) {
		return false
	}
	for _, field := range []string{"peers", "routes"} {
		if wg[field] == nil && len(list(fields, field)) == 0 {
			continue
		}
		if len(list(wg, field)) == 0 || len(list(wg, field)) != len(list(fields, field)) {
			return false
		}
		for _, entry := range members(wg, field) {
			if field == "peers" {
				entry = maps.Clone(entry)
				ips := slices.Clone(list(entry, "allowedIPs"))
				slices.SortFunc(ips, func(a, b any) int {
					x, _ := a.(string)
					y, _ := b.(string)
					return strings.Compare(x, y)
				})
				entry["allowedIPs"] = ips
			}
			if !subtractOne(fields, field, entry) {
				return false
			}
		}
		if fields[field] != nil {
			return false
		}
	}
	return true
}

func wireRule(plan networking.WireGuard) object {
	var sources []string
	for _, p := range plan.Sources() {
		sources = append(sources, p.String())
	}
	slices.Sort(sources)
	var ingress []any
	for _, s := range slices.Compact(sources) {
		ingress = append(ingress, object{"subnet": s})
	}
	return kind("NetworkRuleConfig", object{"name": "chomage-wireguard",
		"portSelector": object{"protocol": "udp", "ports": []any{int(plan.ListenPort)}}, "ingress": ingress})
}

func verifiedMachine(raw []byte, c instance.Config, name string) (map[string]object, error) {
	before, err := configDocuments(raw)
	if err != nil || c.Tunnel == nil || text(before[""], "machine", "type") != c.Machines[name].Role || text(before["HostnameConfig"], "hostname") != c.Machines[name].Hostname {
		return nil, errExternal
	}
	node := c.Tunnel.Peers[name]
	wg := before[wgID]
	private, err := base64.StdEncoding.Strict().DecodeString(text(wg, "privateKey"))
	defer clear(private)
	public, e := networking.PublicKey(private)
	if err != nil || e != nil || public != node.PublicKey || wg["up"] != true || number(wg, "mtu") != networking.WireGuardMTU ||
		!only(wg, "apiVersion", "kind", "name", "up", "mtu", "addresses", "routes", "privateKey", "listenPort", "peers") || !reflect.DeepEqual(list(wg, "addresses"), []any{object{"address": node.Address + "/32"}}) {
		return nil, errExternal
	}
	return before, nil
}

// WithNetworks makes a single verified edit for all interfaces. Only the
// peer, route and UDP fields may change on the management interface.
func WithNetworks(raw []byte, c instance.Config, name string, observed *networking.WireGuard, keys map[string][]byte) ([]byte, error) {
	return ExistingNetworks(raw, c, name, observed, keys, "", networkplan.WireGuardPeer{})
}

// ExistingNetworks preserves a previously admitted peer on this host. The
// caller authenticates its assignment from the full, unlocked inventory.
func ExistingNetworks(raw []byte, c instance.Config, name string, observed *networking.WireGuard, keys map[string][]byte, prepared string, peer networkplan.WireGuardPeer) ([]byte, error) {
	if c.Tunnel == nil || c.Tunnel.Operator == nil || c.Validate() != nil {
		return nil, errExternal
	}
	if prepared != "" {
		if _, ok := c.Machines[prepared]; ok || peer.Address == "" || !networkplan.TunnelKey(peer.PublicKey) {
			return nil, errExternal
		}
		c.Tunnel = c.Tunnel.WithPreparedPeer(prepared, peer)
	}
	return networkEdit(raw, c, name, observed, keys)
}

// networkEdit is the shared ownership check and difference calculation.
// Admission separately verifies the inferred node rules and every unowned
// field against the newly generated native payload.
func networkEdit(raw []byte, c instance.Config, name string, observed *networking.WireGuard, keys map[string][]byte) ([]byte, error) {
	before, err := verifiedMachine(raw, c, name)
	if err != nil {
		return nil, err
	}
	desired, err := networking.Plan(c.Tunnel, name)
	if err != nil {
		return nil, err
	}
	wg := before[wgID]
	if active, ok := storedRelay(c.Tunnel, name, wg); ok {
		desired = active
	}
	if observed == nil {
		observed = &desired
	}
	if !matchesWireGuard(wg, *observed) || !reflect.DeepEqual(before[udpID], wireRule(*observed)) {
		return nil, errExternal
	}

	want, err := additionalNetworks(c, name, keys)
	if err != nil {
		return nil, err
	}
	// WithRelay changes peer ownership only. Keep the existing route order
	// when all source addresses, destinations, metrics and peers match.
	for _, t := range c.Additional {
		if _, ok := t.Peers[name]; !ok {
			continue
		}
		id := "WireguardConfig/" + t.LinkName()
		if _, ok := storedRelay(t, name, before[id]); ok {
			for _, doc := range want {
				if documentID(doc) == id {
					doc["peers"], doc["routes"] = before[id]["peers"], before[id]["routes"]
				}
			}
		}
	}
	owned, err := additionalDocuments(before)
	if err != nil {
		return nil, err
	}
	hosts, err := reconcileAPIRecords(c, before, owned)
	if err != nil {
		return nil, err
	}
	want = append(want, hosts...)
	same := len(want) == len(owned)
	for _, doc := range want {
		id := documentID(doc)
		if before[id] != nil && !owned[id] {
			return nil, errNetwork
		}
		same = same && reflect.DeepEqual(before[id], doc)
	}
	if !matchesWireGuard(wg, desired) || !reflect.DeepEqual(before[udpID], wireRule(desired)) {
		fields := wireFields(desired)
		if fields == nil {
			return nil, errExternal
		}
		maps.Copy(wg, fields)
		before[udpID] = wireRule(desired)
	} else if same {
		return nil, nil
	}

	var docs []object
	for _, doc := range documents(raw) {
		id := documentID(doc)
		if owned[id] {
			delete(before, id)
		} else {
			docs = append(docs, before[id])
		}
	}
	for _, doc := range want {
		before[documentID(doc)] = doc
	}
	out, err := encode(append(docs, want...))
	if err != nil {
		return nil, err
	}
	after, err := configDocuments(out)
	if err != nil || !reflect.DeepEqual(after, before) {
		clear(out)
		return nil, errNetwork
	}
	return out, nil
}
