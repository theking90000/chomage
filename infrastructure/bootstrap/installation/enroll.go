package installation

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"strings"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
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
	name := c.InstallTarget()
	return describeGuest(c, name, c.Machines[name])
}

func describeGuest(c intent.Config, name string, m intent.Machine) string {
	role := "Control plane"
	if m.Role == "worker" {
		role = "Worker"
	}
	summary := fmt.Sprintf("Cluster %s · %s · main\n%s %s at %s · %s %s\nUUID %s · %s %s · observed SSH source %s\nSystem disk %s · %d bytes (%.1f GiB)",
		c.Cluster.Name, c.GitOps.Repository, role, name, m.Address, m.Arch, m.Firmware, m.Identity.UUID,
		m.Provisioning.Link, m.Identity.MAC, m.Provisioning.AdminIPv4, m.Identity.Disk, m.Identity.Bytes, float64(m.Identity.Bytes)/(1<<30))
	if tunnel := TunnelPlan(c); tunnel != "" {
		summary += "\n" + tunnel
	}
	return summary
}

func (i *installer) inspectDebian(ctx context.Context, t debian.Target) (debian.Facts, error) {
	key := i.keys.MachineSSH()
	defer clear(key)
	return i.ops.inspect(ctx, t, key)
}

// Capture the same public declarations as the explicit create command.
// Neither a failed check nor a declined publication loses these inputs.
func (i *installer) firstMachine(ctx context.Context) error {
	var err error
	i.current, err = i.ui.declare(ctx, &i.git.checkout, i.current, "machine")
	if err != nil {
		return err
	}
	answer, err := i.ui.askDefault(ctx, "Add a WireGuard Tunnel for private networking and workers? (yes, no, stop)", "yes")
	if err != nil {
		return err
	}
	switch strings.ToLower(answer) {
	case "y", "yes":
		i.current, err = i.ui.declare(ctx, &i.git.checkout, i.current, "tunnel")
		if err != nil {
			return err
		}
	case "n", "no":
	default:
		return errCancelled
	}
	if err = i.keys.Verify(i.git.checkout.Directory(), i.current); err != nil {
		return err
	}
	return i.git.synchronize(ctx, i.current, i.ui)
}

// Every SSH lookup consumes a declaration already present in Git, whether
// written by hand, by create, or by this invocation's initial questions.
func (i *installer) enroll(ctx context.Context) error {
	if len(i.current.Machines) == 0 {
		if err := i.firstMachine(ctx); err != nil {
			return err
		}
	}
	c := i.current
	if err := i.verifyExisting(ctx); err != nil {
		return err
	}
	name := c.InstallTarget()
	original, declared := c.Machines[name]
	if !declared {
		return errCheckpoint
	}
	var t debian.Target
	if original.NeedsDiscovery() {
		t = debian.Target{Address: original.Address, Arch: original.Arch, Firmware: original.Firmware}
		if p := original.Provisioning; p != nil {
			t.User, t.Port = p.User, p.Port
		}
		var err error
		t, err = i.ui.verifyCandidate(ctx, i.ops.probe, i.ops.host, t)
		if err != nil {
			return err
		}
	} else {
		t = target(original)
	}
	f, err := i.inspectDebian(ctx, t)
	if err != nil {
		return err
	}
	m := original
	if original.NeedsDiscovery() {
		host := original.Hostname
		if host == "" {
			host = name
		}
		m = intent.Machine{
			Role: original.Role, Hostname: host, Address: t.Address, Arch: f.Arch, Firmware: f.Firmware, Identity: f.Identity,
			Provisioning: &intent.Provisioning{User: t.User, Port: t.Port, HostKey: t.HostKey, Link: f.Link.Name, AdminIPv4: f.SSHPeerIPv4 + "/32"},
		}
		if !original.MatchesDiscovery(name, m) {
			return debian.ErrIdentity
		}
	}
	if err = request(c, m, f.BootID).Preflight(f); err != nil {
		return err
	}
	if err = verifyDebianUplink(c, f.Link); err != nil {
		return err
	}
	summary := fmt.Sprintf("\nObserved Debian %s, gateway %s, %d MiB RAM.\nVerify this is the intended disposable guest and the Git repository is private.", f.Version, f.Link.Gateway, f.MemoryBytes>>20)
	if c.Cluster.Trust.SystemUID != "" {
		return i.enrollWorker(ctx, name, m, summary)
	}
	c.Machines = maps.Clone(c.Machines)
	c.Machines[name] = m
	if _, err = intent.Split(c); err != nil {
		return err
	}
	summary += "\nUse the signers created at init to issue Talos and Kubernetes clients. Publish the encrypted clients, plus the public inventory. This step leaves Debian running."
	if err = i.ui.confirm(ctx, describe(c)+summary, "enroll "+name); err != nil {
		return err
	}
	if err = i.verifyCheckpoint(ctx); err != nil {
		return err
	}
	after, ring, err := i.keys.Prepare(ctx, c)
	if err != nil {
		return err
	}
	return i.save(ctx, after, ring)
}

func (i *installer) boot(ctx context.Context) error {
	return i.ramBoot(ctx, "")
}

// On a new invocation an installing checkpoint permits observation only.
// Authenticated proof of the original Debian guest permits offering a fresh
// approval. Talos timeouts or failed SSH authentication can never trigger it.
func (i *installer) resume(ctx context.Context) error {
	if i.debianBoot != "" {
		return nil
	}
	if err := i.verifyCheckpoint(ctx); err != nil {
		return err
	}
	m := i.current.Machines[i.current.InstallTarget()]
	probe, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	f, err := i.inspectDebian(probe, target(m))
	if err != nil {
		return ctx.Err()
	}
	if !intent.UUID(f.BootID) {
		return debian.ErrIdentity
	}
	return i.ramBoot(ctx, f.BootID)
}

func (i *installer) ramBoot(ctx context.Context, resumedBoot string) error {
	c := i.current
	retrying := resumedBoot != ""
	phase := c.Cluster.Trust.Pending
	if i.debianBoot != "" || c.ValidateCredentials() != nil ||
		retrying && (phase != intent.Installing || !intent.UUID(resumedBoot)) ||
		!retrying && phase != intent.Prepared {
		return errCancelled
	}
	if err := i.git.verify(ctx, c); err != nil {
		return err
	}
	if err := i.keys.Verify(i.git.checkout.Directory(), c); err != nil {
		return err
	}
	previous := i.git.checkout.Revision()
	name := c.InstallTarget()
	m := c.Machines[name]
	f, err := i.inspectDebian(ctx, target(m))
	if err != nil {
		return err
	}
	if retrying && f.BootID != resumedBoot {
		return fmt.Errorf("%w, Debian rebooted during the recovery check", debian.ErrIdentity)
	}
	if err = verifyDebianUplink(c, f.Link); err != nil {
		return err
	}
	req, err := request(c, m, f.BootID).Pin(f)
	if err != nil {
		return err
	}
	if _, err = i.keys.Runtime(); err != nil {
		return err
	}
	if c.Cluster.Trust.Joining != "" && !retrying {
		if err = i.preparePeers(ctx); err != nil {
			return err
		}
	}
	release, err := req.Release()
	if err != nil {
		return err
	}
	phrase, description := "erase "+name+" "+m.Identity.Disk, describe(c)
	if retrying {
		phrase = "retry " + phrase
		description += "\nThe original Debian guest still responds with the enrolled key. Continue only if the previous handoff is no longer pending. This creates a new installation approval."
	}
	description += fmt.Sprintf("\nBoot %s · %s/%d via %s\nInstaller %s\nThis replaces Debian and can destroy ALL data on %s. Verify exclusive access, backups, provider reinstall access and DHCPv4 on this address.\nBootstrap will verify up to %d MiB of Talos %s boot images, publish the installation checkpoint, then send the configuration over pinned SSH into RAM. Debian will reboot and Talos will install automatically. Recovery of the old disk requires a separate backup.",
		f.BootID, f.Link.Address, f.Link.PrefixLength, f.Link.Gateway, release.Installer, m.Identity.Disk, (release.Kernel.Size+release.Initramfs.Size+(1<<20)-1)>>20, release.Version)
	if err = i.ui.confirm(ctx, description, phrase); err != nil {
		return err
	}
	req.CacheDir, err = i.ops.fetch(ctx, release)
	if err != nil {
		return err
	}
	if err = i.verifyExisting(ctx); err != nil {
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
	if i.git.checkout.Revision() != previous {
		return errRevision
	}
	if retrying {
		ring, err := i.keys.RenewBoot(c)
		if err != nil {
			return err
		}
		if err = i.save(ctx, c, ring); err != nil {
			return err
		}
	} else if err = i.advance(ctx, intent.Installing, ""); err != nil {
		return err
	}
	stored := i.current.Machines[name]
	if stored.Provisioning == nil || target(stored) != req.Target || stored.Provisioning.AdminIPv4 != req.AdminIPv4.String() ||
		i.current.Cluster.Talos != req.Version || i.current.Cluster.Trust.Pending != intent.Installing {
		return debian.ErrIdentity
	}
	// Generate only for this authenticated reservation. Recheck the
	// installer digest, role, disk, endpoints, signers and network policy
	// at the last boundary before any private configuration is transferred.
	material, err := i.keys.MachineConfig(ctx, i.current)
	if err != nil {
		return err
	}
	defer clear(material)
	verifyConfig := talosconfig.VerifySingle
	if i.current.Cluster.Trust.Joining != "" {
		verifyConfig = talosconfig.VerifyWorker
	}
	if err = verifyConfig(i.current, release.Installer, material); err != nil {
		return err
	}
	req.MachineConfig = material
	if err = i.verifyCheckpoint(ctx); err != nil {
		return err
	}
	key := i.keys.MachineSSH()
	defer clear(key)
	i.debianBoot = f.BootID
	err = i.withReservation(previous, intent.Installing, func(verify func(context.Context) error) error {
		// The Debian helper holds the exclusive guard during verification.
		req.VerifyReservation = verify
		return i.ops.boot(ctx, req, key)
	})
	if errors.Is(err, debian.ErrHandoffUnconfirmed) {
		fmt.Fprintln(i.ui.out, "SSH disconnected during handoff. Checking the installed system without repeating the request.")
		return ctx.Err()
	}
	if err != nil {
		return errors.Join(err, errors.New("installation checkpoint retained, rerun bootstrap to check progress"))
	}
	return nil
}
