package talos

import (
	"context"
	"encoding/base64"
	"net/netip"
	"time"

	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/machine"
	"github.com/theking90000/chomage/packages/network"
	"github.com/theking90000/chomage/packages/talos/internal/debian"
)

func (t target) boot(ctx context.Context, api dynamic.Interface, ssh machine.SSH) (base.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if ssh.Address == "" || len(validation.IsDNS1123Subdomain(ssh.Key)) != 0 {
		return base.Result{}, errConflict
	}
	// TODO: not designed. Verify provisional access for this target and
	// obtain the approved SSH key version for this authenticated session.
	defer clear(sshKey)
	guest, err := debian.Open(ctx, ssh, sshKey)
	if err != nil {
		return base.Result{}, err
	}
	defer guest.Close()
	f, err := guest.Inspect()
	if err != nil {
		return base.Result{}, err
	}
	if err = f.Eligible(); err != nil {
		return base.Result{}, err
	}
	h := host{uuid: f.Identity.UUID, mac: f.Identity.MAC, arch: f.Arch, provisionalBoot: f.BootID,
		disk: f.Identity.Disk, size: uint64(f.Identity.Bytes), partitions: map[string]partition{},
		address: netip.PrefixFrom(netip.MustParseAddr(f.GuestAddress), f.Link.PrefixLength),
		dhcp:    !f.Link.StaticIPv4, gateway: netip.MustParseAddr(f.Link.Gateway), dns: f.Link.Resolvers}
	for _, p := range f.Partitions {
		id := ""
		if f.PartitionTable == "gpt" {
			id = p.UUID
		}
		h.partitions[p.Path] = partition{uint64(p.StartBytes), uint64(p.Bytes), id}
	}
	for _, r := range f.Link.Routes {
		dst, err := netip.ParsePrefix(r.Destination)
		if err != nil || dst.Bits() != 0 && dst.Overlaps(t.node.Subnet) {
			return base.Result{}, errConflict
		}
	}
	if h.address.Overlaps(t.node.Subnet) || t.node.Subnet.Contains(h.gateway) {
		return base.Result{}, errConflict
	}

	// TODO: not designed. Require durable confirmation of this identity,
	// disk layout and boot, a recoverable one-boot peer pair, an exclusive
	// staging grant and the uplink filter. No local status can supply them.
	if !approvedHandoff {
		return base.Result{State: base.Blocked, Message: "need verified boot authority"}, nil
	}
	defer clear(temporaryNodePrivate)
	if !matchesKey(temporaryNodePrivate, bootNodePublic) || !t.temporaryPair(bootNodePublic, bootClientPublic) {
		return base.Result{}, errConflict
	}

	wg := t.link([]network.Peer{{PublicKey: bootClientPublic, AllowedIPs: []string{t.from.Topology.Address}}})
	wg.WireguardPrivateKey = base64.StdEncoding.EncodeToString(temporaryNodePrivate)
	// No install document or permanent key enters this RAM boot.
	data, err := t.configuration(h, wg, nil)
	if err != nil {
		return base.Result{}, err
	}
	defer clear(data)
	if err := t.recheck(ctx, api); err != nil {
		return base.Result{}, err
	}
	transfer, err := guest.Stage(ctx, f, data)
	if err != nil {
		return base.Result{}, err
	}
	if err := t.recheck(ctx, api); err != nil {
		return base.Result{}, err
	}
	if err := transfer.Recheck(); err != nil {
		return base.Result{}, err
	}
	// TODO: not designed. Consume permission for this exact boot under
	// the guest guard. Prevent a second dispatch after a lost reply.
	if !mayDispatch {
		return base.Result{}, errEvidence
	}
	if err := ctx.Err(); err != nil {
		return base.Result{}, err
	}
	if !transfer.Dispatch() {
		return base.Result{State: base.Pending, Message: "handoff unconfirmed, observe private Talos before any further action"}, nil
	}
	return base.Result{State: base.Pending, Message: "verify the private maintenance boot"}, nil
}
