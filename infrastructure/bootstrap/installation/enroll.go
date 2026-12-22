package installation

import (
	"context"
	"errors"
	"fmt"
	"net/netip"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/internal/review"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
	"github.com/theking90000/chomage/infrastructure/machines/debian"
	"golang.org/x/crypto/ssh"
)

type hostProbe func(context.Context, string, uint16) (string, error)
type hostVerification func(context.Context, string, uint16, string) (string, error)

// A declared SSH host key is a constraint. Otherwise compare two signed
// handshakes and show the fingerprint at the disk decision. The SSH client
// never sends a machine configuration before that decision.
func verifyCandidate(ctx context.Context, probe hostProbe, verify hostVerification, candidate debian.Target) (debian.Target, error) {
	if candidate.User == "" {
		candidate.User = "debian"
	}
	if candidate.Port == 0 {
		candidate.Port = 22
	}
	offered, err := probe(ctx, candidate.Address, candidate.Port)
	if err != nil {
		return debian.Target{}, err
	}
	line, err := verify(ctx, candidate.Address, candidate.Port, offered)
	if err != nil {
		return debian.Target{}, err
	}
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil || key.Type() != ssh.KeyAlgoED25519 || string(ssh.MarshalAuthorizedKey(key)) != line+"\n" || ssh.FingerprintSHA256(key) != offered || candidate.HostKey != "" && candidate.HostKey != line {
		return debian.Target{}, debian.ErrIdentity
	}
	candidate.HostKey = line
	return candidate, nil
}

func target(m coreapi.Machine) debian.Target {
	p := m.Provisioning
	return debian.Target{
		Address: p.Address, Port: p.Port, User: p.User, HostKey: p.HostKey,
		Identity: m.Identity, Arch: m.Arch, Firmware: m.Firmware, Link: p.Link,
	}
}

func request(c instance.Config, m coreapi.Machine, bootID string) debian.RAMBootRequest {
	admin, _ := netip.ParsePrefix(m.Provisioning.AdminIPv4)
	req := debian.RAMBootRequest{Target: target(m), ExpectedBootID: bootID, Version: c.Cluster.Talos, AdminIPv4: admin}
	if t := c.Tunnel; t != nil && t.Operator != nil {
		ip := c.NodeAddress(c.InstallTarget())
		req.Network.Node, _ = netip.ParseAddr(ip)
		req.Network.Operator, _ = netip.ParseAddr(t.Operator.Address)
		ep := t.Members[ip].Endpoint
		if ep == "" {
			// A LAN guest without a published endpoint can use the same
			// direct address as SSH for this temporary peer.
			address, _ := netip.ParseAddr(m.Address)
			req.Network.Endpoint = netip.AddrPortFrom(address, 51820)
		} else {
			req.Network.Endpoint, _ = netip.ParseAddrPort(ep)
		}
	}
	return req
}

func (i *installer) inspectDebian(ctx context.Context, t debian.Target) (debian.Facts, error) {
	key := i.keys.MachineSSH()
	defer clear(key)
	return i.ops.inspect(ctx, t, key)
}

func (i *installer) requireProvisioning(name string) error {
	p := i.desired.Machines[name].Provisioning
	if p == nil || p.Address == "" {
		return fmt.Errorf("Machine %s has no provisioning target, restore private Talos access or set spec.provisioning.address for Debian installation", name)
	}
	return nil
}

func (i *installer) discoverDebian(ctx context.Context, name string) (coreapi.Machine, error) {
	if i.opts.PlanOnly {
		return coreapi.Machine{}, review.ErrDeclined
	}
	if err := i.verify(ctx); err != nil {
		return coreapi.Machine{}, err
	}
	if err := i.requireProvisioning(name); err != nil {
		return coreapi.Machine{}, err
	}
	original := i.desired.Machines[name]
	t := target(original)
	t, err := verifyCandidate(ctx, i.ops.probe, i.ops.host, t)
	if err != nil {
		return coreapi.Machine{}, fmt.Errorf("%s has no authenticated Talos response and its Debian SSH identity could not be verified, %w", name, err)
	}
	f, err := i.inspectDebian(ctx, t)
	if err != nil {
		return coreapi.Machine{}, err
	}
	m := original
	m.Hostname = m.NodeHostname(name)
	m.Address = f.Link.Address
	m.Arch, m.Firmware, m.Identity = f.Arch, f.Firmware, f.Identity
	m.Provisioning = &coreapi.Provisioning{Address: t.Address, User: t.User, Port: t.Port, HostKey: t.HostKey, Link: f.Link.Name, AdminIPv4: f.SSHPeerIPv4 + "/32"}
	if !original.MatchesDiscovery(name, m) {
		return coreapi.Machine{}, debian.ErrIdentity
	}
	if err = request(i.desired, m, f.BootID).Preflight(f); err != nil {
		return coreapi.Machine{}, fmt.Errorf("%s, %w", name, err)
	}
	return m, ctx.Err()
}

func (i *installer) wipe(ctx context.Context, name string, m coreapi.Machine, req debian.RAMBootRequest) error {
	p := m.Provisioning
	if p == nil || i.opts.PlanOnly {
		return review.ErrDeclined
	}
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(p.HostKey))
	if err != nil {
		return debian.ErrIdentity
	}
	original := i.desired.Machines[name].Provisioning
	trust := "pinned"
	if original == nil || original.HostKey == "" {
		trust = "first use, verify independently"
	}
	method := "kexec (GRUB one-shot unavailable)"
	if req.UsesGRUB() {
		method = fmt.Sprintf("GRUB one-shot · stage boot files in /boot/grub · temporary WireGuard via %s", req.Network.Endpoint)
	}
	question := fmt.Sprintf("%s · %s · SSH %s (%s)\nBoot method · %s\nErase all data on %s (%.1f GiB) and install Talos?", name, p.Address, ssh.FingerprintSHA256(key), trust, method, m.Identity.Disk, float64(m.Identity.Bytes)/(1<<30))

	return i.ui.Interactive(func(t review.Terminal) error { return review.Ask(ctx, t.Out, t.Line, question) })
}

// Approving a disk is local to this invocation and exact observed boot. All
// machine and source checks run again before the irreversible handoff.
func (i *installer) install(ctx context.Context, state instance.Installation) (string, error) {
	c := state.View(i.desired)
	name := c.InstallTarget()
	m := c.Machines[name]
	if i.opts.PlanOnly || m.Provisioning == nil || c.Cluster.Trust.Pending != instance.Prepared {
		return "", review.ErrDeclined
	}
	if err := c.ValidateCredentials(); err != nil {
		return "", err
	}
	if err := i.verify(ctx); err != nil {
		return "", err
	}
	f, err := i.inspectDebian(ctx, target(m))
	if err != nil {
		return "", err
	}
	if err = verifyDebianUplink(c, f.Link); err != nil {
		return "", err
	}
	req, err := request(c, m, f.BootID).Pin(f)
	if err != nil {
		return "", err
	}
	release, err := req.Release()
	if err != nil {
		return "", err
	}
	state.Pending = instance.Installing
	installing := state.View(i.desired)
	// Bind generation and independent payload verification to the same
	// inspection as Pin. Never change the declarations or other machines.
	if f.Link.StaticIPv4 {
		m.ObservedIPv4 = &coreapi.StaticIPv4{
			Prefix:  netip.PrefixFrom(netip.MustParseAddr(f.Link.Address), f.Link.PrefixLength),
			Gateway: netip.MustParseAddr(f.Link.Gateway), Resolvers: f.Link.Resolvers,
		}
		installing.Machines[name] = m
		i.opts.step("Preserving the verified static IPv4 address, gateway and DNS on " + name)
	}
	material, err := i.keys.MachineConfig(ctx, installing)
	if err != nil {
		return "", err
	}
	defer clear(material)
	check := talosconfig.VerifySingle
	if m.Role == "worker" {
		check = talosconfig.VerifyWorker
	}
	if err = check(installing, release.Installer, material); err != nil {
		return "", err
	}
	if err = i.wipe(ctx, name, m, req); err != nil {
		return "", err
	}
	if err = i.verify(ctx); err != nil {
		return "", err
	}
	req.CacheDir, err = i.ops.fetch(ctx, release)
	if err != nil {
		return "", err
	}
	if c.Cluster.Trust.Joining != "" {
		if err = i.preparePeers(ctx, c); err != nil {
			return "", err
		}
		if err = i.ops.members(ctx, c, i.pair); err != nil {
			return "", err
		}
	}
	latest, err := i.inspectDebian(ctx, req.Target)
	if err != nil {
		return "", err
	}
	if err = req.Preflight(latest); err != nil {
		return "", err
	}
	if err = i.verify(ctx); err != nil {
		return "", err
	}
	req.MachineConfig = material
	req.VerifyReservation = i.once()
	req.Step = i.opts.step
	if req.UsesGRUB() {
		reserve := i.once()
		req.VerifyInstall = func(ctx context.Context) error {
			if c.Cluster.Trust.Joining != "" {
				if err := i.ops.members(ctx, c, i.pair); err != nil {
					return err
				}
			}
			return reserve(ctx)
		}
	}
	key := i.keys.MachineSSH()
	defer clear(key)
	fmt.Fprintf(i.ui.Out, "Installing Talos on %s…\n", name)
	err = i.ops.boot(ctx, req, key)
	if errors.Is(err, debian.ErrHandoffUnconfirmed) {
		fmt.Fprintln(i.ui.Out, "Installation response lost. Checking Talos without repeating the disk request.")
		return f.BootID, ctx.Err()
	}
	if err != nil {
		return "", fmt.Errorf("disk handoff stopped, inspect the guest before another attempt, %w", err)
	}
	return f.BootID, nil
}
