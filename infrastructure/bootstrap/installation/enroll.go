package installation

import (
	"context"
	"errors"
	"fmt"
	"net/netip"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/machines/debian"
)

func target(m intent.Machine) debian.Target {
	p := m.Provisioning
	return debian.Target{
		Address: m.Address, Port: p.Port, User: p.User, HostKey: p.HostKey,
		Identity: m.Identity, Arch: m.Arch, Firmware: m.Firmware, Link: p.Link,
	}
}

func request(c intent.Config, m intent.Machine, bootID string) debian.RAMBootRequest {
	admin, _ := netip.ParsePrefix(m.Provisioning.AdminIPv4)
	return debian.RAMBootRequest{Target: target(m), ExpectedBootID: bootID, Version: c.Cluster.Talos, AdminIPv4: admin}
}

func describe(c intent.Config) string {
	name := c.Names()[0]
	m := c.Machines[name]
	return fmt.Sprintf("Cluster %s · %s · main\nControl plane %s at %s · %s %s\nUUID %s · %s %s · admin %s\nSystem disk %s · %d bytes (%.1f GiB)",
		c.Cluster.Name, c.GitOps.Repository, name, m.Address, m.Arch, m.Firmware, m.Identity.UUID,
		m.Provisioning.Link, m.Identity.MAC, m.Provisioning.AdminIPv4, m.Identity.Disk, m.Identity.Bytes, float64(m.Identity.Bytes)/(1<<30))
}

func (i *installer) inspectDebian(ctx context.Context, t debian.Target) (debian.Facts, error) {
	key := i.keys.MachineSSH()
	defer clear(key)
	return i.ops.inspect(ctx, t, key)
}

// An initial machine may be interactive, a short declaration, or fully
// pinned. All three follow the same independent verification and approval.
func (i *installer) enroll(ctx context.Context) error {
	c := i.current
	var name string
	var t debian.Target
	var err error
	if len(c.Machines) == 0 {
		name, t, err = i.ui.enrollment(ctx, i.ops.host)
		if err != nil {
			return err
		}
	} else {
		name = c.Names()[0]
		m := c.Machines[name]
		if m.NeedsDiscovery() {
			t = debian.Target{Address: m.Address, Arch: m.Arch, Firmware: m.Firmware}
			if p := m.Provisioning; p != nil {
				t.User, t.Port = p.User, p.Port
			}
			t, err = i.ui.verifyCandidate(ctx, i.ops.host, t)
			if err != nil {
				return err
			}
		} else {
			t = target(m)
		}
	}
	f, err := i.inspectDebian(ctx, t)
	if err != nil {
		return err
	}
	if c.Machines[name].NeedsDiscovery() {
		original, declared := c.Machines[name]
		host := original.Hostname
		if host == "" {
			host = name
		}
		c.Machines = map[string]intent.Machine{name: {
			Role: "controlplane", Hostname: host, Address: t.Address, Arch: f.Arch, Firmware: f.Firmware, Identity: f.Identity,
			Provisioning: &intent.Provisioning{User: t.User, Port: t.Port, HostKey: t.HostKey, Link: f.Link.Name, AdminIPv4: f.SSHPeerIPv4 + "/32"},
		}}
		if declared && !matchesDeclaration(name, original, c.Machines[name]) {
			return debian.ErrIdentity
		}
	}
	m := c.Machines[name]
	if err = request(c, m, f.BootID).Preflight(f); err != nil {
		return err
	}
	if _, err = intent.Split(c); err != nil {
		return err
	}
	if err = i.ui.confirm(ctx, describe(c)+fmt.Sprintf("\nObserved Debian %s, gateway %s, %d MiB RAM.\nVerify this is the intended disposable guest and the Git repository is private.\nGenerate and publish encrypted Talos and Kubernetes signers and clients, plus the public inventory. This step leaves Debian running.", f.Version, f.Link.Gateway, f.MemoryBytes>>20), "enroll "+name); err != nil {
		return err
	}
	if err = i.git.verify(ctx, i.current); err != nil {
		return err
	}
	after, ring, err := i.keys.Prepare(ctx, c)
	if err != nil {
		return err
	}
	return i.save(ctx, after, ring)
}

func (i *installer) boot(ctx context.Context) error {
	c := i.current
	name := c.Names()[0]
	m := c.Machines[name]
	f, err := i.inspectDebian(ctx, target(m))
	if err != nil {
		return err
	}
	req, err := request(c, m, f.BootID).Pin(f)
	if err != nil {
		return err
	}
	if _, err = i.keys.Runtime(); err != nil {
		return err
	}
	release, err := req.Release()
	if err != nil {
		return err
	}
	if err = i.ui.confirm(ctx, describe(c)+fmt.Sprintf("\nBoot %s · %s/%d via %s\nVerify exclusive access, provider console recovery and DHCPv4 on this address. Keep the console open.\nFetch and verify up to %d MiB of Talos %s boot images, publish the boot checkpoint and interrupt Debian once. SSH will disconnect. The maintenance API allows %s.\nDisk installation needs separate approval.", f.BootID, f.Link.Address, f.Link.PrefixLength, f.Link.Gateway, (release.Kernel.Size+release.Initramfs.Size+(1<<20)-1)>>20, release.Version, req.AdminIPv4), "boot "+name); err != nil {
		return err
	}
	req.CacheDir, err = i.ops.fetch(ctx, release)
	if err != nil {
		return err
	}
	// A download can take minutes. Verify the approved boot again before
	// consuming the durable reservation. The transport also rechecks it.
	latest, err := i.inspectDebian(ctx, req.Target)
	if err != nil {
		return err
	}
	if err = req.Preflight(latest); err != nil {
		return err
	}
	if err = i.advance(ctx, intent.Booting, ""); err != nil {
		return err
	}
	stored := i.current.Machines[name]
	if stored.Provisioning == nil || target(stored) != req.Target || stored.Provisioning.AdminIPv4 != req.AdminIPv4.String() ||
		i.current.Cluster.Talos != req.Version || i.current.Cluster.Trust.Pending != intent.Booting {
		return debian.ErrIdentity
	}
	key := i.keys.MachineSSH()
	defer clear(key)
	if err = i.ops.boot(ctx, req, key); err != nil {
		return errors.Join(err, errors.New("boot checkpoint retained, inspect the provider console before continuing, no automatic second handoff"))
	}
	i.debianBoot = f.BootID
	return nil
}
