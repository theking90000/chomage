package talosenrollment

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"io/fs"
	"strings"
	"sync"
	"time"

	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"

	"github.com/theking90000/chomage/packages/network"
	"github.com/theking90000/chomage/packages/talos"
	"github.com/theking90000/chomage/packages/talosenrollment/internal/debian"
)

type bootNetwork struct {
	relayed bool
	address string
	from    network.View
	key     []byte
	mu      sync.Mutex
	cert    []byte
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
	key, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		return nil, "", errors.New("cannot generate a temporary WireGuard key")
	}
	defer clear(key[:])
	return base64.StdEncoding.AppendEncode(nil, key[:]), key.PublicKey().String(), nil
}

// GRUB receives the inspected uplink and network access only. The disposable
// pair authenticates maintenance even when a relay terminates the carrier.
func (t *target) maintenanceConfig(ctx context.Context, f debian.Facts, relay *target) ([]byte, *bootNetwork, error) {
	node, from := t.node, t.from
	if (node.Endpoint == "" && relay == nil) || !node.Subnet.Addr().IsPrivate() {
		return nil, nil, blocked("a GRUB handoff needs a direct WireGuard endpoint or managed relay and private addresses")
	}
	if relay != nil {
		if err := checkManagementSubnet(f, maintenanceSubnet); err != nil {
			return nil, nil, err
		}
		node.Address, from.Address = maintenanceGuest, maintenanceClient
		node.Topology.Address, from.Topology.Address = node.Address+"/32", from.Address+"/32"
		node.Subnet, from.Subnet = maintenanceSubnet, maintenanceSubnet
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
	n := &bootNetwork{from: from, key: local, address: node.Address, relayed: relay != nil}
	if relay != nil {
		wg, err = t.viaRelay(ctx, n, relay.node, wg)
		if err != nil {
			clear(n.key)
			return nil, nil, err
		}
	}
	data, err := append(uplink(f.Link), wg...).build()
	if err != nil {
		clear(n.key)
		return nil, nil, err
	}
	return data, n, nil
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
	n := a.temporary
	ctx, cancel := context.WithDeadline(ctx, a.expires)
	defer cancel()
	conn, closeDevices, err := n.dial(ctx, t)
	if err != nil {
		return err
	}
	defer closeDevices()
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
	if err = t.approveBoot(ctx, a.facts, a.maintenanceID, nil); err != nil {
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
