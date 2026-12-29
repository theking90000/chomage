package talosenrollment

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/netip"
	"time"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/theking90000/chomage/packages/credentials"
	"github.com/theking90000/chomage/packages/talosenrollment/internal/debian"
)

// The pins only constrain what we may observe after dispatch. They do not
// authorize an installation and are never written to Resources.
type attempt struct {
	request               request
	machineRev            revision
	networkRevision       string
	accessFrom            string
	baseHash, installHash [32]byte
	facts                 debian.Facts
	temporary             *bootNetwork
	maintenanceID         string
	expires               time.Time
}

func (a *attempt) expired() bool { return !time.Now().Before(a.expires) }

func (a *attempt) matches(t *target) bool {
	return a.request.same(t.request) && a.machineRev == t.machineRev && a.accessFrom == t.accessFrom &&
		a.networkRevision == t.node.Revision && a.baseHash == sha256.Sum256(t.config)
}

func (n *bootNetwork) clear() {
	clear(n.key)
	if n.relay != nil {
		clear(n.relay.key)
		clear(n.relay.guestKey)
	}
}

func (a *attempt) clear() {
	if a.temporary != nil {
		a.temporary.clear()
		a.temporary = nil
	}
}

// Re-render to check the exact configuration, including the node's private
// key. No secret from the original render needs to survive a reboot.
func (a *attempt) check(ctx context.Context, t *target) ([]byte, error) {
	if err := t.recheck(ctx); err != nil {
		return nil, err
	}
	data, err := t.installConfig(ctx, a.facts)
	if err != nil {
		return nil, err
	}
	if !a.matches(t) || sha256.Sum256(data) != a.installHash || a.expired() {
		clear(data)
		return nil, blocked("installation inputs changed or boot expired, inspect the host before retrying")
	}
	return data, nil
}

func (t *target) sshKey(ctx context.Context) ([]byte, error) {
	name := t.provisioning.SSH.Key
	key, err := credentials.Resolve(ctx, credentials.Ref{Name: name})
	if err != nil {
		return nil, blocked("resolve SSH Credential/%s: %v", name, err)
	}
	return key, nil
}

func (t *target) checkUplink(f debian.Facts) error {
	subnet := t.node.Subnet
	uplink := netip.PrefixFrom(netip.MustParseAddr(f.GuestAddress), f.Link.PrefixLength)
	if t.selection.Kubernetes != "" {
		docs, err := parse(t.config)
		if err != nil {
			return err
		}
		if err := checkRanges(docs, uplink); err != nil {
			return err
		}
	}
	if subnet.Overlaps(uplink) ||
		subnet.Contains(netip.MustParseAddr(f.SSHPeerIPv4)) || subnet.Contains(netip.MustParseAddr(f.Link.Gateway)) {
		return blocked("WireGuard subnet overlaps the Debian management network")
	}
	for _, ip := range f.Link.Resolvers {
		if subnet.Contains(ip) {
			return blocked("WireGuard subnet includes an uplink resolver")
		}
	}
	for _, r := range f.Link.Routes {
		dst := netip.MustParsePrefix(r.Destination)
		if dst.Bits() != 0 && subnet.Overlaps(dst) {
			return blocked("WireGuard subnet overlaps a Debian uplink route")
		}
		for _, ip := range []string{r.Source, r.Gateway} {
			if ip != "" && subnet.Contains(netip.MustParseAddr(ip)) {
				return blocked("WireGuard subnet conflicts with a Debian route")
			}
		}
	}
	return nil
}

func (r *reconciler) provision(ctx context.Context, t, relay *target) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	s := t.provisioning.SSH
	if len(validation.IsDNS1123Subdomain(s.Key)) != 0 {
		return blocked("Machine/%s requires a valid Credential name in spec.provisioning.ssh.key", t.Machine)
	}
	access := "root"
	switch s.User {
	case "debian":
		access = "debian using sudo -n"
	case "root", "":
	default:
		return blocked("inspection requires an explicit root or debian provisioning account")
	}
	if s.Port == 0 {
		s.Port = 22
	}
	desc := fmt.Sprintf("Talos did not answer over WireGuard. Inspect provisional Machine/%s at %q port %d as %s using Credential/%s?", t.Machine, s.Address, s.Port, access, s.Key)
	if s.HostKey == "" {
		desc += "\nNo host key declared. The first Ed25519 key will be pinned for this inspection and handoff only."
	}
	if err := approve(ctx, desc, "INSPECT "+t.Machine); err != nil {
		return err
	}
	if err := t.recheck(ctx); err != nil {
		return err
	}
	key, err := t.sshKey(ctx)
	if err != nil {
		return err
	}
	keyHash := sha256.Sum256(key)
	guest, err := debian.Open(ctx, s, key)
	clear(key)
	if err != nil {
		return blocked("open pinned SSH connection to Machine/%s: %v", t.Machine, err)
	}
	defer guest.Close()
	f, err := guest.Inspect()
	if err != nil {
		return blocked("inspect Machine/%s as %s: %v", t.Machine, access, err)
	}
	if err = f.Eligible(); err != nil {
		return blocked("cannot boot Machine/%s: %v", t.Machine, err)
	}
	if err = t.checkUplink(f); err != nil {
		return err
	}
	payload, err := t.installConfig(ctx, f)
	if err != nil {
		return err
	}
	defer clear(payload)
	a := &attempt{request: t.request, machineRev: t.machineRev, networkRevision: t.node.Revision, accessFrom: t.accessFrom,
		facts: f, baseHash: sha256.Sum256(t.config), installHash: sha256.Sum256(payload), expires: time.Now().Add(10 * time.Minute)}
	if f.UsesGRUB() {
		payload, a.temporary, err = t.maintenanceConfig(f, relay)
		if err != nil {
			return err
		}
		defer clear(payload)
		defer func() {
			if r.boots[t.name] != a {
				a.clear()
			}
		}()
	}
	if err = t.approveBoot(ctx, f, "", relay); err != nil {
		return err
	}
	images, err := f.Download(ctx)
	if err != nil {
		return blocked("download or verify Talos %s for %s: %v", debian.Version, f.Arch, err)
	}
	check := func() error {
		current, err := a.check(ctx, t)
		clear(current)
		if err != nil {
			return err
		}
		key, err := t.sshKey(ctx)
		if err != nil {
			return err
		}
		defer clear(key)
		if sha256.Sum256(key) != keyHash {
			return blocked("SSH credential changed after inspection")
		}
		return ctx.Err()
	}
	if err = check(); err != nil {
		return err
	}
	transfer, err := guest.Stage(ctx, f, images, payload)
	if err != nil {
		return blocked("stage verified Talos boot on Machine/%s: %v", t.Machine, err)
	}
	if err = check(); err != nil {
		return err
	}
	if relay != nil {
		var trial *relayTransport
		if a.temporary != nil {
			trial = a.temporary.relay
		}
		if err = relay.prepareRelay(ctx, r.boots[relay.name], trial); err != nil {
			return err
		}
		if err = check(); err != nil {
			return err
		}
	}
	if err = transfer.Recheck(); err != nil {
		return blocked("Debian boot, guard or disk changed before handoff")
	}
	if err = ctx.Err(); err != nil {
		return err
	}

	// From this point an interrupted connection may mean a successful boot.
	r.boots[t.name] = a
	a.expires = time.Now().Add(10 * time.Minute)
	if !transfer.Dispatch() {
		return pending("handoff response lost, verify the boot without replaying it")
	}
	return pending("dispatched approved Debian handoff, verify the new boot")
}
