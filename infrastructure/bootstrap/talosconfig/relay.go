package talosconfig

import (
	"encoding/base64"
	"reflect"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/networking"
)

// WithRelay changes only the ownership of indirect prefixes. Reject any
// disagreement between the stored configuration and the kernel observation.
func WithRelay(raw []byte, c intent.Config, name string, t *intent.Tunnel, from, to string) ([]byte, error) {
	docs, err := verifiedMachine(raw, c, name)
	if err != nil {
		return nil, err
	}
	before, err := networking.PlanVia(t, name, from)
	if err != nil {
		return nil, err
	}
	after, err := networking.PlanVia(t, name, to)
	if err != nil {
		return nil, err
	}
	id := "WireguardConfig/" + t.LinkName()
	wg := docs[id]
	key, err := base64.StdEncoding.Strict().DecodeString(text(wg, "privateKey"))
	defer clear(key)
	pub, e := networking.PublicKey(key)
	if err != nil || e != nil || pub != t.Peers[name].PublicKey || !matchesWireGuard(wg, before) {
		return nil, errExternal
	}
	if matchesWireGuard(wg, after) {
		return nil, nil
	}
	fields := wireFields(after)
	if fields == nil {
		return nil, errExternal
	}
	wg["peers"] = fields["peers"]
	ordered := documents(raw)
	for i, doc := range ordered {
		if documentID(doc) == id {
			ordered[i] = wg
		}
	}
	out, err := encode(ordered)
	if err != nil {
		return nil, err
	}
	check, err := configDocuments(out)
	if err != nil || !reflect.DeepEqual(docs, check) || !matchesWireGuard(check[id], after) {
		clear(out)
		return nil, errExternal
	}
	return out, nil
}
