package talosenrollment

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"time"

	"github.com/theking90000/chomage/packages/network"
	"github.com/theking90000/chomage/packages/network/wireguard"
	"github.com/theking90000/chomage/packages/talos"
)

// Resolve only the management path. No dependency on cluster convergence,
// inventory order, or the relay's etcd and Kubernetes health.
func (t *target) relayForBoot(ctx context.Context, all requests) (*target, error) {
	name, err := network.RelayMember(ctx, t.from, t.node)
	if denied(err) {
		return nil, blocked("read relay for NetworkMember/%s: access denied", t.Network.Member)
	}
	if err != nil {
		return nil, unknown("waiting for a coherent relay route to NetworkMember/%s", t.Network.Member)
	}
	if name == "" {
		return nil, nil
	}
	for _, req := range all {
		if req.Network.Member != name {
			continue
		}
		relay, err := req.resolve(ctx, all)
		if err != nil {
			return nil, err
		}
		if relay.node.Revision != t.node.Revision || relay.accessFrom != t.accessFrom {
			clear(relay.config)
			return nil, blocked("relay NetworkMember/%s requires the same management source and network revision", name)
		}
		return relay, nil
	}
	return nil, blocked("cannot verify relay NetworkMember/%s without a TalosEnrollment", name)
}

const relayTTL = 4 * time.Minute

// Check the authenticated relay before offering a boot, and again immediately
// before dispatch. Only a GRUB boot needs a temporary network trial.
func (r *target) prepareRelay(ctx context.Context, boot *attempt, trial *relayTransport) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	client, err := r.connect(ctx, 6*time.Second)
	if errors.Is(err, errNoConnection) {
		return unknown("waiting for WireGuard access to relay NetworkMember/%s", r.Network.Member)
	}
	if err != nil {
		return err
	}
	defer client.Close()
	o, err := observe(ctx, client)
	if err != nil {
		return err
	}
	defer clear(o.Active)
	defer clear(o.Persistent)
	if o.Stage != "running" {
		return unknown("waiting for relay NetworkMember/%s to start", r.Network.Member)
	}
	if boot != nil && !boot.matches(r) {
		return blocked("relay enrollment changed during boot")
	}
	if err = verifyBoot(o, boot); err != nil {
		return err
	}
	if err = checkLink(o, r.node, true); err != nil {
		return unknown("waiting for relay NetworkMember/%s: %v", r.Network.Member, err)
	}
	if trial == nil {
		return nil
	}
	change, err := r.relayConfig(o, trial)
	if err != nil {
		return err
	}
	defer clear(change)
	// A trial advances the active version even after rollback. An initial
	// active-only boot needs an identical saved baseline for verifyBoot.
	if len(o.Persistent) == 0 {
		if err = client.Apply(ctx, o.Active, talos.NoReboot, true); err != nil {
			return blocked("cannot preview saving the initial relay baseline: %v", err)
		}
		if err = r.confirmRelay(ctx, client, o); err != nil {
			return err
		}
		if err = client.Apply(ctx, o.Active, talos.NoReboot, false); err != nil {
			return blocked("saving initial relay baseline unconfirmed: %v", err)
		}
		readback, err := r.connect(ctx, 6*time.Second)
		if err != nil {
			return unknown("waiting for relay baseline readback")
		}
		defer readback.Close()
		saved, err := observe(ctx, readback)
		if err != nil {
			return err
		}
		defer clear(saved.Active)
		defer clear(saved.Persistent)
		if saved.BootID != o.BootID || saved.UUID != o.UUID || !bytes.Equal(saved.Active, o.Active) || !bytes.Equal(saved.Persistent, o.Active) {
			return unknown("waiting for unchanged relay baseline to be saved")
		}
		o, client = saved, readback
	}
	if err = client.Trial(ctx, change, relayTTL, true); err != nil {
		return blocked("relay rejected temporary WireGuard preview: %v", err)
	}
	if err = r.confirmRelay(ctx, client, o); err != nil {
		return err
	}
	trial.until = time.Now().Add(relayTTL)
	if err = client.Trial(ctx, change, relayTTL, false); err != nil {
		return blocked("relay trial unconfirmed, check relay before retrying: %v", err)
	}
	defer clear(trial.guestKey)
	if err = wireguard.ProbePair(ctx, trial.From, trial.To, trial.key, trial.guestKey, maintenancePort); err != nil {
		return blocked("relay NetworkMember/%s did not forward temporary UDP traffic, guest reboot withheld", r.Network.Member)
	}
	return nil
}

// Append only disposable /32 peers and routes. Never replace a permanent
// peer, grant the temporary addresses API ingress, or persist the trial.
func (r *target) relayConfig(o *talos.Observation, trial *relayTransport) ([]byte, error) {
	docs, err := parse(o.Active)
	if err != nil {
		return nil, err
	}
	base, err := parse(r.config)
	if err != nil {
		return nil, err
	}
	if err = r.verifyIdentity(o, docs, base); err != nil {
		return nil, err
	}
	wg := docs.find("WireguardConfig", "wg0")
	if _, err = storedView(r.node, wg); err != nil {
		return nil, err
	}
	want, err := normalizedNetwork(r.node, text(wg, "privateKey"))
	if err != nil {
		return nil, err
	}
	for _, expected := range want {
		if !reflect.DeepEqual(expected, docs.find(text(expected, "kind"), text(expected, "name"))) {
			return nil, unknown("waiting for stored relay WireGuard topology")
		}
	}
	for _, p := range trial.Peers {
		wg["peers"] = append(list(wg, "peers"), object{"publicKey": p.PublicKey, "allowedIPs": []any{p.AllowedIPs[0]}})
		wg["routes"] = append(list(wg, "routes"), object{"destination": p.AllowedIPs[0], "source": r.node.Address})
	}
	data, err := docs.build()
	if err != nil {
		return nil, err
	}
	encoded, err := parse(data)
	if err != nil || !reflect.DeepEqual(encoded, docs) {
		clear(data)
		return nil, blocked("cannot preserve unrelated configuration during relay trial")
	}
	return data, nil
}

func (r *target) confirmRelay(ctx context.Context, client *talos.Client, o *talos.Observation) error {
	latest, err := observe(ctx, client)
	if err != nil {
		return err
	}
	defer clear(latest.Active)
	defer clear(latest.Persistent)
	if latest.BootID != o.BootID || latest.UUID != o.UUID || latest.ActiveVersion != o.ActiveVersion ||
		!bytes.Equal(latest.Active, o.Active) || !bytes.Equal(latest.Persistent, o.Persistent) {
		return unknown("relay changed during temporary network preview")
	}
	if err = verifyBoot(latest, nil); err != nil {
		return err
	}
	if err = checkLink(latest, r.node, true); err != nil {
		return err
	}
	return r.recheck(ctx)
}
