package talosenrollment

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"syscall"
	"time"

	"github.com/theking90000/chomage/packages/credentials"
	"github.com/theking90000/chomage/packages/network"
	"github.com/theking90000/chomage/packages/network/topology"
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

// The declared peer is the only route to the installed API. In particular,
// a failed TLS handshake is never a reason to try SSH.
func (t *target) connect(ctx context.Context, timeout time.Duration) (*talos.Client, error) {
	client, _, err := t.openAPI(ctx, timeout, false)
	return client, err
}

func (t *target) openAPI(ctx context.Context, timeout time.Duration, enrolling bool) (*talos.Client, bool, error) {
	addr, err := netip.ParseAddr(t.node.Address)
	if err != nil || !addr.Is4() || !t.from.Subnet.Contains(addr) {
		return nil, false, blocked("invalid target address")
	}
	auth, err := talos.ClientTLS(ctx, t.Configuration, addr.String(), 10*time.Minute)
	if err != nil {
		return nil, false, blocked("issue client for TalosConfiguration/%s: %v", t.Configuration, err)
	}
	if !sameCA(t.config, auth.RootCAs) {
		return nil, false, unknown("Talos CA changed during client issuance")
	}
	device, err := network.ClientFromContext(ctx, t.accessFrom)
	if errors.Is(err, network.ErrIncomplete) || err == nil && device.Revision() != t.from.Revision {
		return nil, false, unknown("network publication changed for NetworkMember/%s", t.accessFrom)
	}
	if err != nil {
		return nil, false, blocked("access NetworkMember/%s: %v", t.accessFrom, err)
	}
	dial, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, err := device.DialTCP(dial, netip.AddrPortFrom(addr, apiPort))
	if err != nil {
		if ctx.Err() == nil && (dial.Err() != nil || unreachable(err)) {
			return nil, false, errNoConnection
		}
		return nil, false, unknown("cannot dial Talos on Machine/%s", t.Machine)
	}
	maintenance := false
	if enrolling {
		pinned, e := talos.MaintenanceTLS(dial, conn, auth)
		if e != nil {
			return nil, false, unknown("cannot verify Talos TLS on Machine/%s", t.Machine)
		}
		if pinned != nil {
			auth, maintenance = pinned, true
		}
		conn, err = device.DialTCP(dial, netip.AddrPortFrom(addr, apiPort))
		if err != nil {
			return nil, false, unknown("Talos connection changed during observation")
		}
	}
	client, err := talos.NewClient(ctx, conn, auth)
	if err != nil {
		conn.Close()
		return nil, false, unknown("cannot open Talos client for Machine/%s", t.Machine)
	}
	return client, maintenance, nil
}

func (t *target) startCheck(ctx context.Context, check string) func(error) {
	slog.DebugContext(ctx, "Talos check started", "machine", t.Machine, "check", check)
	start := time.Now()
	return func(err error) {
		slog.DebugContext(ctx, "Talos check finished", "machine", t.Machine, "check", check, "duration", time.Since(start), "failed", err != nil)
	}
}

func (r *reconciler) observeTarget(ctx context.Context, t *target, boot *attempt, check *memberCheck) error {
	timeout := 6 * time.Second
	if t.node.Endpoint == "" && t.from.Endpoint != "" {
		// This side learns the remote endpoint from its 25 second keepalive.
		timeout = 35 * time.Second
	}
	if boot != nil {
		// Allow the first connection to cross an approved reboot.
		timeout = 90 * time.Second
	}
	probe, cancel := context.WithTimeout(ctx, timeout+45*time.Second)
	defer cancel()
	finish := t.startCheck(probe, "connect")
	client, maintenance, err := t.openAPI(probe, timeout, t.provisioning != nil && (boot == nil || !boot.submitted))
	finish(err)
	if err != nil {
		return err
	}
	defer client.Close()
	finish = t.startCheck(probe, "observe")
	o, err := observe(probe, client)
	finish(err)
	if err != nil {
		return err
	}
	defer clear(o.Active)
	defer clear(o.Persistent)
	if maintenance {
		if o.Stage != "maintenance" {
			return blocked("untrusted certificate on installed Talos API")
		}
		return r.installMaintenance(ctx, t, client, o)
	}
	if boot == nil && t.retired == "" && t.selection.Kubernetes != "" {
		if move := t.transition(o); move != nil {
			return move
		}
	}
	if err = verifyBoot(o, boot); err != nil {
		return err
	}
	finish = t.startCheck(probe, "compare")
	change, err := t.compare(probe, o)
	finish(err)
	if err != nil {
		return err
	}
	defer clear(change)
	if len(change) == 0 {
		finish = t.startCheck(probe, "recheck")
		err = t.recheck(probe)
		finish(err)
		if err != nil {
			return err
		}
		if t.selection.Etcd != "" {
			finish = t.startCheck(probe, "etcd")
			err = check.observeEtcd(probe, t, client, o)
			finish(err)
			if err != nil {
				return err
			}
		}
		// A waiting API server must not suppress the etcd observation.
		if t.selection.Kubernetes != "" {
			finish = t.startCheck(probe, "kubernetes-health")
			err = client.KubernetesHealth(probe, t.selection.Type == "controlplane")
			finish(err)
			if err != nil {
				if denied(err) {
					return blocked("read Kubernetes health: access denied")
				}
				return unknown("Kubernetes on Machine/%s: %v", t.Machine, err)
			}
		}
		return nil
	}

	if err = t.recheck(probe); err != nil {
		return err
	}
	if err = client.Apply(probe, change, talos.NoReboot, true); err != nil {
		return blocked("Talos rejected the no-reboot preview, check restart requirements: %v", err)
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
	readback, err := t.connect(probe, 6*time.Second)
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

// gVisor reports an unreachable relay destination as text inside net.OpError.
func unreachable(err error) bool {
	if errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.ENETUNREACH) {
		return true
	}
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "connect" && op.Err != nil && op.Err.Error() == "no route to host"
}
