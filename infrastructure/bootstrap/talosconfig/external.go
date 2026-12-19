package talosconfig

import (
	"encoding/base64"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/theking90000/chomage/configuration/intent"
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

// WithWireGuard changes only the public routing fields and the wg0 UDP
// rule. Keep the local identity, recovery key and cluster policies intact.
func WithWireGuard(raw []byte, c intent.Config, name string, observed networking.WireGuard) ([]byte, error) {
	t := c.Tunnel
	if t == nil || t.Operator == nil || c.Validate() != nil {
		return nil, errExternal
	}
	node, ok := t.Peers[name]
	desired, err := networking.Plan(t, name)
	if !ok || err != nil {
		return nil, errExternal
	}
	before, err := configDocuments(raw)
	if err != nil || text(before[""], "machine", "type") != c.Machines[name].Role || text(before["HostnameConfig"], "hostname") != c.Machines[name].Hostname {
		return nil, errExternal
	}
	wg := before[wgID]
	private, err := base64.StdEncoding.Strict().DecodeString(text(wg, "privateKey"))
	defer clear(private)
	public, e := networking.PublicKey(private)
	if err != nil || e != nil || public != node.PublicKey || !reflect.DeepEqual(list(wg, "addresses"), []any{object{"address": node.Address + "/32"}}) || !matchesWireGuard(wg, observed) {
		return nil, errExternal
	}
	rule := before[udpID]
	if !reflect.DeepEqual(rule, wireRule(observed)) {
		return nil, errExternal
	}
	next := wireRule(desired)
	if matchesWireGuard(wg, desired) && reflect.DeepEqual(rule, next) {
		return nil, nil
	}
	fields := wireFields(desired)
	if fields == nil {
		return nil, errExternal
	}
	for k, v := range fields {
		wg[k] = v
	}
	before[udpID] = next
	docs := documents(raw)
	for i, doc := range docs {
		if id := documentID(doc); id == wgID || id == udpID {
			docs[i] = before[id]
		}
	}
	out, err := encode(docs)
	if err != nil {
		return nil, err
	}
	after, err := configDocuments(out)
	if err != nil || !reflect.DeepEqual(before, after) {
		clear(out)
		return nil, errExternal
	}
	return out, nil
}
