package talosenrollment

import (
	"context"
	"errors"
	"time"

	"github.com/theking90000/chomage/packages/network"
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

// Check the authenticated relay before offering a boot, and again immediately
// before dispatch.
func (r *target) checkRelay(ctx context.Context, boot *attempt) error {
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
	return nil
}
