package profile

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"maps"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
)

func TestTunnelCredentialCustody(t *testing.T) {
	c, err := config(newFixture(t).root)
	must(t, err)
	c.Tunnel = &intent.Tunnel{Name: "test", Subnet: "10.68.0.0/24", Hub: "cp", Endpoint: "203.0.113.1:51820"}
	t1, b1, err := enrollHub(c)
	must(t, err)
	defer clear(b1)
	t2, b2, err := enrollHub(c)
	must(t, err)
	defer clear(b2)
	if c.Tunnel.Peers != nil || t1.Peers["cp"].PublicKey == t2.Peers["cp"].PublicKey {
		t.Fatal("reused key or mutated draft")
	}
	files := map[string][]byte{tunnelFile: b1}
	if checkTunnel(c, files) == nil {
		t.Fatal("accepted private key on an unbound draft")
	}
	c.Tunnel = t1
	c.Cluster.Trust.Pending = intent.Prepared
	keys, err := tunnelKeys(c, files)
	must(t, err)
	defer wipe(keys)
	uuid := c.Machines["cp"].Identity.UUID
	if len(keys[uuid]) != 32 {
		t.Fatal("missing private key")
	}
	key := base64.StdEncoding.EncodeToString(keys[uuid])
	doc, err := intent.Encode(intent.NewResource("Tunnel", t1.Name, t1))
	must(t, err)
	if bytes.Contains(doc, []byte(key)) || !bytes.Contains(doc, []byte(t1.Peers["cp"].PublicKey)) {
		t.Fatal("wrong half of the key pair in Git")
	}
	changed := maps.Clone(keys)
	changed["unexpected"] = keys[uuid]
	extra, err := json.Marshal(changed)
	must(t, err)
	defer clear(extra)
	duplicate := bytes.Join([][]byte{b1[:len(b1)-1], b1[1:]}, []byte(","))
	defer clear(duplicate)
	for _, bad := range [][]byte{nil, {}, []byte("null"), []byte("{}"), b2, extra, duplicate, bytes.Repeat([]byte{0}, 32)} {
		if checkTunnel(c, map[string][]byte{tunnelFile: bad}) == nil {
			t.Fatal("invalid tunnel archive accepted")
		}
	}
	if checkTunnel(c, nil) == nil {
		t.Fatal("no private keys in protected state")
	}
	m := c.Machines["cp"]
	m.Identity.UUID = "59e927e5-2450-46c9-8682-07af5d6e0fd8"
	c.Machines["cp"] = m
	if checkTunnel(c, files) == nil {
		t.Fatal("private key assigned to a different guest")
	}
	c.Tunnel = nil
	if checkTunnel(c, files) == nil {
		t.Fatal("unexpected key for direct network")
	}
}
