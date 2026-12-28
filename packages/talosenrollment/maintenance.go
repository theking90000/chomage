package talosenrollment

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"io/fs"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/theking90000/chomage/packages/network"
	"github.com/theking90000/chomage/packages/network/wireguard"
	"github.com/theking90000/chomage/packages/talos"
	"github.com/theking90000/chomage/packages/talosenrollment/internal/debian"
)

type bootNetwork struct {
	from network.View
	key  []byte
	mu   sync.Mutex
	cert []byte
}

// The one-use WireGuard key delivered over pinned SSH authenticates the
// maintenance server. Keep its self-signed TLS certificate pinned across dials.
func (n *bootNetwork) verify(cs tls.ConnectionState) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(cs.PeerCertificates) == 0 {
		return debian.ErrIdentity
	}
	raw := cs.PeerCertificates[0].Raw
	if n.cert == nil {
		n.cert = bytes.Clone(raw)
	}
	if !bytes.Equal(n.cert, raw) {
		return debian.ErrIdentity
	}
	return nil
}

func temporaryKey() ([]byte, string, error) {
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, "", errors.New("cannot generate a temporary WireGuard key")
	}
	raw := key.Bytes()
	defer clear(raw)
	return base64.StdEncoding.AppendEncode(nil, raw), base64.StdEncoding.EncodeToString(key.PublicKey().Bytes()), nil
}

// GRUB writes the image to the provisional disk. Include only the
// inspected uplink and an isolated pair of temporary WireGuard peers.
func (t *target) maintenanceConfig(f debian.Facts) ([]byte, *bootNetwork, error) {
	node, from := t.node, t.from
	if node.Endpoint == "" || !node.Subnet.Addr().IsPrivate() {
		return nil, nil, blocked("a GRUB handoff needs a direct WireGuard endpoint and private addresses")
	}
	host, hostPub, err := temporaryKey()
	if err != nil {
		return nil, nil, err
	}
	defer clear(host)
	local, localPub, err := temporaryKey()
	if err != nil {
		return nil, nil, err
	}
	node.Key, node.PublicKey = "", hostPub
	node.Topology.Peers = []network.Peer{{PublicKey: localPub, AllowedIPs: []string{from.Topology.Address}}}
	from.Key, from.PublicKey, from.Endpoint = "", localPub, ""
	from.Topology.Peers = []network.Peer{{PublicKey: hostPub, AllowedIPs: []string{node.Topology.Address}, Endpoint: node.Endpoint}}
	wg, err := wireguardDocs(node, string(host), f.SSHPeerIPv4+"/32")
	if err != nil {
		clear(local)
		return nil, nil, err
	}
	data, err := append(uplink(f.Link), wg...).build()
	if err != nil {
		clear(local)
		return nil, nil, err
	}
	return data, &bootNetwork{from: from, key: local}, nil
}

func (a *attempt) maintenance(o *talos.Observation) error {
	f := a.facts
	if err := platform(o); err != nil {
		return err
	}
	if o.Stage != "maintenance" || o.BootID == f.BootID || a.maintenanceID != "" && a.maintenanceID != o.BootID ||
		o.Arch != f.Arch || !strings.EqualFold(o.UUID, f.Identity.UUID) || !uplinkMatches(o, f) {
		return blocked("maintenance boot does not match the inspected Debian guest")
	}
	found := false
	for _, d := range o.Disks {
		if d.Path == f.Identity.Disk {
			if found || !d.Writable || d.Layered || d.Size != uint64(f.Identity.Bytes) {
				return blocked("maintenance disk changed")
			}
			found = true
		} else if d.Writable {
			return blocked("unexpected writable disk in maintenance")
		}
	}
	if !found {
		return blocked("missing Debian root disk in maintenance")
	}
	want := map[string]debian.Partition{}
	for _, p := range f.Partitions {
		want[p.Path] = p
	}
	for _, p := range o.Partitions {
		if p.Parent != f.Identity.Disk {
			continue
		}
		old, ok := want[p.Path]
		if !ok || p.Offset != uint64(old.StartBytes) || p.Size != uint64(old.Bytes) ||
			strings.EqualFold(p.Label, "STATE") || f.PartitionTable == "gpt" && !strings.EqualFold(old.UUID, p.UUID) {
			return blocked("partition layout changed in maintenance")
		}
		delete(want, p.Path)
	}
	if len(want) != 0 {
		return blocked("incomplete Debian partition inventory in maintenance")
	}
	a.maintenanceID = o.BootID
	return nil
}

func (a *attempt) resume(ctx context.Context, t *target) error {
	if a.temporary == nil {
		return unknown("approved handoff dispatched, installed boot not yet verified, check the guest console")
	}
	if a.expired() {
		return blocked("maintenance access expired, inspect the host before a fresh boot")
	}
	ctx, cancel := context.WithDeadline(ctx, a.expires)
	defer cancel()
	n := a.temporary
	device, err := wireguard.Open(n.from, n.key)
	if err != nil {
		return blocked("cannot open temporary WireGuard network")
	}
	defer device.Close()
	dial, stop := context.WithTimeout(ctx, 90*time.Second)
	conn, err := device.DialTCP(dial, netip.AddrPortFrom(netip.MustParseAddr(t.node.Address), apiPort))
	stop()
	if err != nil {
		return unknown("cannot reach the temporary peer, check the GRUB boot and forwarded UDP endpoint")
	}
	client, err := talos.NewClient(ctx, conn, &tls.Config{InsecureSkipVerify: true, VerifyConnection: n.verify})
	if err != nil {
		conn.Close()
		return unknown("cannot open maintenance client")
	}
	defer client.Close()
	inspect := func() error {
		read, stop := context.WithTimeout(ctx, 20*time.Second)
		defer stop()
		o, err := observe(read, client)
		if err != nil {
			return err
		}
		defer clear(o.Active)
		defer clear(o.Persistent)
		return a.maintenance(o)
	}
	if err = inspect(); err != nil {
		return err
	}
	if err = t.approveBoot(ctx, a.facts, a.maintenanceID); err != nil {
		return err
	}
	payload, err := a.check(ctx, t)
	if err != nil {
		return err
	}
	defer clear(payload)
	if err = inspect(); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}

	// Applying the permanent network can cut off this very connection.
	// Consume temporary access before dispatch, including on a lost reply.
	a.clear()
	send, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	if err = client.Apply(send, payload, talos.Auto, false); err != nil {
		if denied(err) {
			return blocked("apply installation configuration: access denied")
		}
		if errors.Is(err, fs.ErrInvalid) {
			return blocked("Talos rejected the installation configuration, inspect the maintenance console")
		}
		return pending("installation response unconfirmed, verify the installed boot without replay")
	}
	return pending("installation submitted, verify the installed boot")
}
