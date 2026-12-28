package talosenrollment

import (
	"bytes"
	"context"
	"errors"
	"net/netip"
	"time"

	"github.com/theking90000/chomage/packages/credentials"
	"github.com/theking90000/chomage/packages/network"
	"github.com/theking90000/chomage/packages/network/topology"
	"github.com/theking90000/chomage/packages/network/wireguard"
	"github.com/theking90000/chomage/packages/talos"
)

const apiPort = 50000

var errNoConnection = errors.New("no Talos connection")

func privateKey(ctx context.Context, v network.View) ([]byte, error) {
	key, err := credentials.Resolve(ctx, credentials.Ref{Name: v.Key})
	if err != nil {
		return nil, blocked("resolve WireGuard Credential/%s: %v", v.Key, err)
	}
	raw, public, err := topology.ParsePrivateKey(key)
	clear(raw)
	if err != nil || public != v.PublicKey {
		clear(key)
		return nil, unknown("Credential/%s does not match the published WireGuard identity", v.Key)
	}
	return key, nil
}

type tunnel struct {
	revision string
	device   *wireguard.Network
}
type tunnels map[string]tunnel

func (ds tunnels) close() {
	for _, d := range ds {
		d.device.Close()
	}
}

func (ds tunnels) open(ctx context.Context, t *target) (*wireguard.Network, error) {
	key, err := privateKey(ctx, t.from)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	name := t.Network.AccessFrom
	if d, ok := ds[name]; ok {
		if d.revision == t.from.Revision {
			return d.device, nil
		}
		d.device.Close()
		delete(ds, name)
	}
	device, err := wireguard.Open(t.from, key)
	if err != nil {
		return nil, blocked("cannot open WireGuard for NetworkMember/%s", name)
	}
	ds[name] = tunnel{t.from.Revision, device}
	return device, nil
}

// The declared peer is the only route to the installed API. In particular,
// a failed TLS handshake is never a reason to try SSH.
func (t *target) connect(ctx context.Context, ds tunnels, timeout time.Duration) (*talos.Client, error) {
	addr, err := netip.ParseAddr(t.node.Address)
	if err != nil || !addr.Is4() || !t.from.Subnet.Contains(addr) {
		return nil, blocked("invalid target address")
	}
	auth, err := talos.ClientTLS(ctx, t.Configuration, addr.String(), 10*time.Minute)
	if err != nil {
		return nil, blocked("issue client for TalosConfiguration/%s: %v", t.Configuration, err)
	}
	if !sameCA(t.config, auth.RootCAs) {
		return nil, unknown("Talos CA changed during client issuance")
	}
	device, err := ds.open(ctx, t)
	if err != nil {
		return nil, err
	}
	dial, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, err := device.DialTCP(dial, netip.AddrPortFrom(addr, apiPort))
	if err != nil {
		if dial.Err() != nil && ctx.Err() == nil {
			return nil, errNoConnection
		}
		return nil, unknown("cannot dial Talos on Machine/%s", t.Machine)
	}
	client, err := talos.NewClient(ctx, conn, auth)
	if err != nil {
		conn.Close()
		return nil, unknown("cannot open Talos client for Machine/%s", t.Machine)
	}
	return client, nil
}

func (t *target) installed(ctx context.Context, ds tunnels, boot *attempt) error {
	timeout := 6 * time.Second
	if t.node.Endpoint == "" && t.from.Endpoint != "" {
		// This side learns the remote endpoint from its 25 second keepalive.
		timeout = 35 * time.Second
	}
	if boot != nil && boot.temporary == nil {
		// Give the single connection attempt after installation time to
		// cross the reboot. Never poll for the next stage.
		timeout = 90 * time.Second
	}
	probe, cancel := context.WithTimeout(ctx, timeout+45*time.Second)
	defer cancel()
	client, err := t.connect(probe, ds, timeout)
	if err != nil {
		return err
	}
	defer client.Close()
	o, err := observe(probe, client)
	if err != nil {
		return err
	}
	defer clear(o.Active)
	defer clear(o.Persistent)
	if err = verifyBoot(o, boot); err != nil {
		return err
	}
	change, err := t.compare(probe, o)
	if err != nil {
		return err
	}
	defer clear(change)
	if len(change) == 0 {
		return t.recheck(probe)
	}

	if err = t.recheck(probe); err != nil {
		return err
	}
	if err = client.Apply(probe, change, talos.NoReboot, true); err != nil {
		return blocked("preview Talos configuration update: %v", err)
	}
	latest, err := observe(probe, client)
	if err != nil {
		return err
	}
	defer clear(latest.Active)
	defer clear(latest.Persistent)
	if latest.BootID != o.BootID || latest.UUID != o.UUID || !bytes.Equal(latest.Active, o.Active) ||
		!bytes.Equal(latest.Persistent, o.Persistent) || latest.ActiveVersion != o.ActiveVersion {
		return unknown("boot or configuration changed during preview")
	}
	if err = verifyBoot(latest, boot); err != nil {
		return err
	}
	again, err := t.compare(probe, latest)
	defer clear(again)
	if err != nil {
		return err
	}
	if !bytes.Equal(change, again) {
		return unknown("planned configuration changed during preview")
	}
	if err = t.recheck(probe); err != nil {
		return err
	}

	// Always read back through a fresh connection, even after a lost reply.
	writeErr := client.Apply(probe, change, talos.NoReboot, false)
	readback, err := t.connect(probe, ds, 6*time.Second)
	if err != nil {
		return unknown("configuration update unconfirmed, check access before retrying")
	}
	defer readback.Close()
	after, err := observe(probe, readback)
	if err != nil {
		return err
	}
	defer clear(after.Active)
	defer clear(after.Persistent)
	if after.BootID != o.BootID || after.UUID != o.UUID || !bytes.Equal(after.Active, change) ||
		!bytes.Equal(after.Persistent, change) {
		if writeErr != nil {
			return blocked("Talos configuration update unconfirmed: %v", writeErr)
		}
		return unknown("saved Talos configuration does not yet match the update")
	}
	return pending("saved configuration update, verify live state")
}

func observe(ctx context.Context, c *talos.Client) (*talos.Observation, error) {
	o, err := c.Observe(ctx)
	if denied(err) {
		return nil, blocked("inspect Talos: access denied")
	}
	if err != nil {
		return nil, unknown("inspect Talos: %v", err)
	}
	return o, nil
}
