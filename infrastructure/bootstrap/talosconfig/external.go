package talosconfig

import (
	"encoding/base64"
	"errors"
	"maps"
	"net/netip"
	"reflect"
	"slices"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/networking"
)

var errExternal = errors.New("wg0 configuration differs from verified WireGuard peers or routes, refusing to modify it")

// WithExternalPeers changes only paired roaming peers and their dedicated
// host routes. Both the running kernel and the stored config must agree.
func WithExternalPeers(raw []byte, c intent.Config, observed map[string]string) ([]byte, error) {
	t := c.Tunnel
	if t == nil || t.Operator == nil || c.Validate() != nil {
		return nil, errExternal
	}
	prior := *t
	prior.External = observed
	c.Tunnel = &prior
	if c.Validate() != nil {
		return nil, errExternal
	}
	if maps.Equal(observed, t.External) {
		return nil, nil
	}
	before, err := configDocuments(raw)
	if err != nil || text(before[""], "machine", "type") != "controlplane" || text(before["HostnameConfig"], "hostname") != c.Machines[t.Hub].Hostname {
		return nil, errExternal
	}
	const id = "WireguardConfig/wg0"
	wg := before[id]
	hub := t.Peers[t.Hub]
	private, err := base64.StdEncoding.Strict().DecodeString(text(wg, "privateKey"))
	defer clear(private)
	public, e := networking.PublicKey(private)
	ep, epErr := netip.ParseAddrPort(t.Endpoint)
	if err != nil || e != nil || public != hub.PublicKey || epErr != nil || number(wg, "listenPort") != int(ep.Port()) || !reflect.DeepEqual(list(wg, "addresses"), []any{object{"address": hub.Address + "/32"}}) {
		return nil, errExternal
	}

	pair := func(ip, key string, external bool) (object, object) {
		dst := ip + "/32"
		peer := object{"publicKey": key, "allowedIPs": []any{dst}}
		route := object{"destination": dst, "source": hub.Address}
		if external {
			route["metric"] = networking.ExternalMetric
		}
		return peer, route
	}
	for ip, key := range observed {
		peer, route := pair(ip, key, true)
		if !subtractOne(wg, "peers", peer) || !subtractOne(wg, "routes", route) {
			return nil, errExternal
		}
	}
	// Preserve the original ordering of all node and recovery entries.
	check := object{"peers": slices.Clone(list(wg, "peers")), "routes": slices.Clone(list(wg, "routes"))}
	match := func(member intent.TunnelPeer) bool {
		peer, route := pair(member.Address, member.PublicKey, false)
		return subtractOne(check, "peers", peer) && subtractOne(check, "routes", route)
	}
	if !match(*t.Operator) {
		return nil, errExternal
	}
	for name, m := range t.Peers {
		if name != t.Hub && !match(m) {
			return nil, errExternal
		}
	}
	if len(check) != 0 {
		return nil, errExternal
	}
	for _, ip := range slices.Sorted(maps.Keys(t.External)) {
		peer, route := pair(ip, t.External[ip], true)
		wg["peers"] = append(list(wg, "peers"), peer)
		wg["routes"] = append(list(wg, "routes"), route)
	}
	docs := documents(raw)
	for _, doc := range docs {
		if documentID(doc) == id {
			doc["peers"], doc["routes"] = wg["peers"], wg["routes"]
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
