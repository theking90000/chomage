package profile

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/networking"
)

func TestTunnelCredentialCustody(t *testing.T) {
	c, err := config(newFixture(t).root)
	must(t, err)
	c.Tunnel = &intent.Tunnel{Name: "test", Subnet: "10.68.0.0/24", Hub: "cp", Endpoint: "203.0.113.1:51820"}
	t1, b1, err := assignTunnel(c, nil)
	must(t, err)
	defer clear(b1)
	t2, b2, err := assignTunnel(c, nil)
	must(t, err)
	defer clear(b2)
	if c.Tunnel.Peers != nil || c.Tunnel.Operator != nil || t1.Peers["cp"].PublicKey == t2.Peers["cp"].PublicKey ||
		t1.Operator == nil || t2.Operator == nil || t1.Operator.PublicKey == t2.Operator.PublicKey ||
		t1.Operator.Address != "10.68.0.254" || t1.Operator.Source != "" || t1.Operator.PublicKey == t1.Peers["cp"].PublicKey {
		t.Fatal("reused key or mutated draft")
	}
	files := map[string][]byte{tunnelFile: b1}
	if checkTunnel(c, files) == nil {
		t.Fatal("accepted private key on an unbound draft")
	}
	c.Tunnel = t1
	keys, err := tunnelKeys(c, files)
	must(t, err)
	defer wipe(keys)
	uuid := guestSlot(t, keys)
	if uuid == c.Machines["cp"].Identity.UUID {
		t.Fatal("persisted observed UUID")
	}
	if len(keys) != 2 || len(keys[uuid]) != 32 || len(keys[operatorSlot]) != 32 || bytes.Equal(keys[uuid], keys[operatorSlot]) {
		t.Fatal("missing private key")
	}
	key := base64.StdEncoding.EncodeToString(keys[uuid])
	doc, err := intent.Encode(intent.NewResource("Tunnel", t1.Name, t1))
	must(t, err)
	if bytes.Contains(doc, []byte(key)) || !bytes.Contains(doc, []byte(t1.Peers["cp"].PublicKey)) ||
		bytes.Contains(doc, []byte(base64.StdEncoding.EncodeToString(keys[operatorSlot]))) || !bytes.Contains(doc, []byte(t1.Operator.PublicKey)) {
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
	if checkTunnel(c, files) != nil {
		t.Fatal("new key assignment depends on hardware")
	}
	c.Cluster.Trust.Pending = intent.Prepared
	if checkTunnel(c, files) == nil {
		t.Fatal("legacy hardware key binding bypassed")
	}
	c.Tunnel = nil
	if checkTunnel(c, files) == nil {
		t.Fatal("unexpected key for direct network")
	}
}

func TestLegacyTunnelAuthorityAndKeys(t *testing.T) {
	f := newFixture(t)
	f.seal(t)
	c, err := config(f.root)
	must(t, err)
	s, err := Open(f.root, c)
	must(t, err)
	defer s.Close()
	if b, err := s.OperatorKey(c); err == nil || b != nil {
		t.Fatal("returned an operator for a standalone session")
	}
	private, public, err := newTunnelKey()
	must(t, err)
	defer clear(private)
	n := intent.Tunnel{Name: "test", Subnet: "10.68.0.0/30", Hub: "cp", Endpoint: "203.0.113.1:51820"}
	c.Tunnel, err = n.WithPeer("cp", public, "")
	must(t, err)
	// Compute the protected authority from the previous literal encoding.
	// Neither absent fields nor a new JSON field order may alter its digest.
	legacy := fmt.Appendf(nil, `{"Name":"test","Hub":"cp","Endpoint":"203.0.113.1:51820","Subnet":"10.68.0.0/30","Peers":{"cp":{"Address":"10.68.0.1","PublicKey":"%s"}}}`, public)
	trust, err := json.Marshal(c.Cluster.Trust)
	must(t, err)
	auth := fmt.Appendf(nil, `{"Name":"%s","Trust":%s,"Remote":"%s","Tunnel":"sha256:%x"}`, fixtureName, trust, c.GitOps.Repository, sha256.Sum256(legacy))
	if !bytes.Equal(auth, authority(c)) {
		t.Fatal("legacy authority bytes changed")
	}
	uuid := c.Machines["cp"].Identity.UUID
	raw := fmt.Appendf(nil, `{"%s":"%s"}`, uuid, base64.StdEncoding.EncodeToString(private))
	defer clear(raw)
	candidate := maps.Clone(s.files)
	candidate["authority.json"], candidate[tunnelFile] = auth, raw
	ring, err := sealed(c, &s.box, candidate)
	must(t, err)
	root := desiredCopy(t, c, ring)
	f.cleanHome(t)
	before := capture(t, root)
	legacySession, err := OpenRuntime(t.Context(), root, c, nil)
	must(t, err)
	defer legacySession.Close()
	must(t, legacySession.Verify(root, c))
	if b, err := legacySession.OperatorKey(c); err == nil || b != nil || !bytes.Equal(legacySession.files[tunnelFile], raw) {
		t.Fatal("silently upgraded a legacy archive")
	}
	keys, err := tunnelKeys(c, legacySession.files)
	must(t, err)
	defer wipe(keys)
	c.Machines["west"] = intent.Machine{Role: "worker", Address: "192.0.2.11"}
	if _, data, err := assignTunnel(c, legacySession.files); err == nil || data != nil {
		t.Fatal("silently upgraded a legacy network")
	}
	assertSame(t, before, root)
}

func guestSlot(t *testing.T, keys map[string][]byte) string {
	t.Helper()
	for name := range keys {
		if name != operatorSlot {
			return name
		}
	}
	t.Fatal("missing guest key")
	return ""
}

func TestOperatorKeyVerifiesCustodyEveryTime(t *testing.T) {
	f, c, _, _ := nativeDesired(t, "", true)
	s, err := OpenDesired(t.Context(), f.root, c)
	must(t, err)
	defer s.Close()
	before := capture(t, f.root, f.profile)
	first, err := s.OperatorKey(c)
	must(t, err)
	defer clear(first)
	pub, err := networking.PublicKey(first)
	must(t, err)
	if pub != c.Tunnel.Operator.PublicKey || pub == c.Tunnel.Peers["cp"].PublicKey {
		t.Fatal("operator public key mismatch")
	}
	copyKey, err := s.OperatorKey(c)
	must(t, err)
	clear(copyKey)
	next, err := s.OperatorKey(c)
	must(t, err)
	defer clear(next)
	if !bytes.Equal(first, next) || s.temp != "" {
		t.Fatal("caller cleared session storage or operator key reached a projected profile")
	}
	reject := func(session *Session, target intent.Config) {
		t.Helper()
		if b, err := session.OperatorKey(target); err == nil || b != nil {
			t.Fatal("released credentials outside the matching operator session")
		}
	}
	reject(nil, c)
	wrong := c
	wrong.Cluster.Trust.Pending = intent.Installing
	reject(s, wrong)
	changed := *c.Tunnel
	changed.Operator = nil
	wrong = c
	wrong.Tunnel = &changed
	reject(s, wrong)
	changed.Operator = &intent.TunnelPeer{Address: c.Tunnel.Operator.Address, PublicKey: c.Tunnel.Peers["cp"].PublicKey}
	reject(s, wrong)
	keys, err := tunnelKeys(c, s.files)
	must(t, err)
	defer wipe(keys)
	uuid := guestSlot(t, keys)
	original := s.files[tunnelFile]
	for _, invalid := range []map[string][]byte{
		{uuid: keys[uuid]},
		{uuid: keys[operatorSlot], operatorSlot: keys[uuid]},
		{uuid: keys[uuid], operatorSlot: keys[uuid]},
		{uuid: keys[uuid], operatorSlot: make([]byte, 32)},
		{uuid: keys[uuid], "other": keys[operatorSlot]},
		{uuid: keys[uuid], operatorSlot: keys[operatorSlot], "extra": keys[uuid]},
	} {
		b, err := json.Marshal(invalid)
		must(t, err)
		s.files[tunnelFile] = b
		reject(s, c)
		clear(b)
	}
	s.files[tunnelFile] = original
	for _, file := range []string{"talos-secrets.yaml", "kubeconfig"} {
		saved := s.files[file]
		s.files[file] = append(bytes.Clone(saved), first...)
		reject(s, c)
		clear(s.files[file])
		s.files[file] = base64.StdEncoding.AppendEncode(bytes.Clone(saved), first)
		reject(s, c)
		clear(s.files[file])
		s.files[file] = saved
	}
	must(t, s.Verify(f.root, c))
	s.Close()
	reject(s, c)
	assertSame(t, before, f.root, f.profile)
}
