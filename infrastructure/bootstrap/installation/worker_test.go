package installation

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/artifacts"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
	"github.com/theking90000/chomage/infrastructure/machines/debian"
	"github.com/theking90000/chomage/infrastructure/machines/peering"
)

const (
	workerDebian    = "517f0325-d1ab-40a5-b250-3852d8e95570"
	workerInstalled = "517f0325-d1ab-40a5-b250-3852d8e95572"
	workerEgress    = "203.0.113.42"
)

func hubAnswers() []string {
	return []string{"", "provider", "enroll beacon", "erase beacon /dev/vda", "initialize synthetic", "bind synthetic"}
}

func workerAnswers() []string {
	return []string{"", "arm-pin", workerEgress, "enroll arm", "review peers arm", "peer beacon arm", "erase arm /dev/vda", "bind arm"}
}

// Reuse the control-plane drill, with independent worker hardware and a
// separate boot on each OS. Only guest transports and API reads are mocked.
func withWorker(t *testing.T, d *drill) {
	t.Helper()
	old := d.ops
	m := machine(t)
	m.Role, m.Arch, m.Firmware, m.Hostname, m.Address = "worker", "arm64", "uefi", "arm", "192.168.10.11"
	m.Identity.UUID, m.Identity.MAC = "59e927e5-2450-46c9-8682-07af5d6e0fd9", "02:00:00:00:00:11"
	m.Provisioning.AdminIPv4 = "192.168.10.7/32"
	release, err := artifacts.Select(d.current.Cluster.Talos, m.Arch)
	must(t, err)
	ssh := d.keys.MachineSSH()
	t.Cleanup(func() { clear(ssh) })
	linked, installed := false, false
	verify := func(phase string) {
		t.Helper()
		must(t, d.verifyCheckpoint(t.Context()))
		c := d.current
		if c.Cluster.Trust.Pending != phase || c.Cluster.Trust.SystemUID != systemUID || c.InstallTarget() != "arm" || !reflect.DeepEqual(c.Machines["arm"], m) ||
			c.NodeAddress("beacon") != "10.68.0.1" || c.NodeAddress("arm") != "10.68.0.2" || c.Tunnel.Peers["arm"].Source != workerEgress {
			t.Fatal("worker action with stale or wrong authority", phase)
		}
	}
	d.ops.members = func(ctx context.Context, c intent.Config, dir string) error {
		if dir == "" || c.Cluster.Trust.SystemUID != systemUID || c.InstallTarget() != "arm" || c.Cluster.Trust.Joining != "" && !linked {
			t.Fatal("expected prior cluster and exact installed peers")
		}
		return ctx.Err()
	}
	workerProbe := offeredHost(t, m.Address, 22, m.Provisioning.HostKey)
	d.ops.probe = func(ctx context.Context, ip string, port uint16) (string, error) {
		if ip != m.Address {
			return old.probe(ctx, ip, port)
		}
		return workerProbe(ctx, ip, port)
	}
	d.ops.host = func(ctx context.Context, ip string, port uint16, pin string) (string, error) {
		if ip != m.Address {
			return old.host(ctx, ip, port, pin)
		}
		if port != 22 || pin != "arm-pin" {
			t.Fatal("wrong worker SSH verification")
		}
		return m.Provisioning.HostKey, nil
	}
	d.ops.inspect = func(ctx context.Context, pin debian.Target, key []byte) (debian.Facts, error) {
		if pin.Address != m.Address {
			return old.inspect(ctx, pin, key)
		}
		if pin.HostKey != m.Provisioning.HostKey || pin.User != "debian" || !bytes.Equal(ssh, key) {
			t.Fatal("wrong worker credential")
		}
		if d.current.Cluster.Trust.Pending != "" && pin != target(m) {
			t.Fatal("missing approved worker pins")
		}
		if installed {
			if d.debianBoot != "" {
				t.Fatal("probed Debian again in the dispatching process")
			}
			return debian.Facts{}, debian.ErrUnreachable
		}
		return debian.Facts{OSID: "debian", Version: "13", Arch: m.Arch, Firmware: m.Firmware, Hypervisor: "kvm", Identity: m.Identity,
			SSHHostKey: pin.HostKey, SSHPort: pin.Port, SSHUser: pin.User, BootID: workerDebian, SSHPeerIPv4: "192.168.10.7", RootPartition: "/dev/vda2", MemoryBytes: 4 << 30, AvailableBytes: 3 << 30,
			KexecConfigured: true, KexecFileConfigured: true, Lockdown: "none", SecureBoot: "disabled", HandoffGuard: "clear", BootIdle: true,
			Partitions: []debian.Partition{{Type: "0xef", Path: "/dev/vda1", Filesystem: "vfat", Mountpoints: []string{"/boot/efi"}}, {Type: "0x83", Path: "/dev/vda2", Mountpoints: []string{"/"}}},
			Link:       debian.Link{Name: "ens3", MTU: 1500, Address: m.Address, MAC: m.Identity.MAC, PrefixLength: 24, Gateway: "192.168.10.1", Routes: []debian.Route{{Destination: "0.0.0.0/0", Gateway: "192.168.10.1", Source: m.Address}}}}, nil
	}
	d.ops.peers = func(ctx context.Context, c intent.Config, dir string, review peering.Review) error {
		verify(intent.Prepared)
		if e := review.Confirm(ctx, "Inspect the installed configuration", "review peers arm"); e != nil {
			return e
		}
		must(t, review.Verify(ctx))
		change, e := review.Plan(ctx, "beacon")
		must(t, e)
		defer clear(change.Payload)
		op := c.Tunnel.Operator
		if op == nil || !bytes.Contains(change.Payload, []byte(op.PublicKey)) || !bytes.Contains(change.Payload, []byte(op.Address+"/32")) ||
			bytes.Contains(change.Payload, []byte(m.Address)) || bytes.Contains(change.Payload, []byte(workerEgress+"/32")) ||
			bytes.Count(change.Payload, []byte("0.0.0.0/0")) != 1 || change.Previous == change.Desired {
			t.Fatal("worker changed the public WireGuard listener or displaced the operator")
		}
		if linked {
			return nil
		}
		if e = review.Confirm(ctx, "Authorize peer on beacon", "peer beacon arm"); e != nil {
			return e
		}
		linked = true
		d.effects = append(d.effects, "peers")
		return nil
	}
	d.ops.fetch = func(ctx context.Context, r artifacts.Release) (string, error) {
		if r.Arch != "arm64" {
			return old.fetch(ctx, r)
		}
		if r != release || !linked {
			t.Fatal("wrong worker release or unprepared peers")
		}
		return "/synthetic", nil
	}
	d.ops.boot = func(ctx context.Context, req debian.RAMBootRequest, key []byte) error {
		if req.Target.Address != m.Address {
			return old.boot(ctx, req, key)
		}
		if req.VerifyReservation == nil {
			t.Fatal("worker dispatch without a fresh reservation")
		}
		must(t, req.VerifyReservation(ctx))
		verify(intent.Installing)
		if installed || !linked || req.Target != target(m) || req.CacheDir != "/synthetic" || req.ExpectedBootID != workerDebian || !bytes.Equal(ssh, key) {
			t.Fatal("wrong worker handoff")
		}
		c, raw := d.current, req.MachineConfig
		must(t, talosconfig.VerifyWorker(c, release.Installer, raw))
		if bytes.Contains(raw, []byte(c.Tunnel.Operator.PublicKey)) || bytes.Contains(raw, []byte(c.Tunnel.Operator.Address)) {
			t.Fatal("operator appeared in a worker configuration")
		}
		if talosconfig.VerifySingle(c, release.Installer, raw) == nil {
			t.Fatal("control plane credentials in worker dispatch")
		}
		installed = true
		d.effects = append(d.effects, "install arm")
		return debian.ErrHandoffUnconfirmed
	}
	d.ops.joined = func(ctx context.Context, c intent.Config, dir string) (string, error) {
		verify(intent.Installing)
		if !installed {
			t.Fatal("observed a worker before dispatch")
		}
		return workerInstalled, ctx.Err()
	}
}

func checkWorker(t *testing.T, d *drill, retried bool) {
	t.Helper()
	stages := []string{intent.Prepared, intent.Installing, intent.StartingEtcd, "", intent.Prepared, intent.Installing}
	if retried {
		stages = append(stages, intent.Installing)
	}
	stages = append(stages, "")
	if !slices.Equal(d.effects, []string{"install", "etcd", "peers", "install arm"}) ||
		!slices.Equal(d.published, stages) {
		t.Fatal("unexpected action or checkpoint", d.effects, d.published)
	}
	if d.current.NeedsInstallation() || d.current.Cluster.Trust.SystemUID != systemUID || d.current.Cluster.Trust.Joining != "" || d.current.Machines["arm"].Arch != "arm64" {
		t.Fatal("invalid final membership")
	}
	must(t, d.current.Validate())
	must(t, d.verifyCheckpoint(t.Context()))
}

func TestWorkerAlongsideHub(t *testing.T) {
	d := simulate(t)
	worker := sectionYAML(t, "machine", "New worker")
	prefix, suffix := declare(t, d, "---\n"+string(exampleYAML(t, "tunnel"))+"---\n"+string(worker))
	withWorker(t, d)
	d.ui = answers(append(hubAnswers(), workerAnswers()...)...)
	var transcript bytes.Buffer
	d.ui.out = &transcript
	if _, e := d.run(t.Context()); e != nil {
		t.Fatal(e, d.effects, d.published)
	}
	checkWorker(t, d, false)
	files, e := intent.ReadFiles(d.git.checkout.Directory())
	must(t, e)
	if !bytes.HasPrefix(files[declaredPath], prefix) || !bytes.HasSuffix(files[declaredPath], suffix) || len(files) != 2 {
		t.Fatal("changed the operator's resource layout")
	}
	for _, value := range []string{"Worker arm at 192.168.10.11", "10.68.0.2", workerEgress + "/32", "10.68.0.1"} {
		if !strings.Contains(transcript.String(), value) {
			t.Fatal("missing network distinction", value)
		}
	}
	if strings.Contains(transcript.String(), "PRIVATE KEY") || strings.Contains(transcript.String(), "privateKey:") {
		t.Fatal("leaked credential")
	}
}

func TestAddWorkerLaterAndRecover(t *testing.T) {
	d := simulate(t)
	declareTunnel(t, d)
	d.ui = answers(hubAnswers()...)
	_, err := d.run(t.Context())
	must(t, err)
	d.checkResult(t, false)
	trust := d.current.Cluster.Trust
	j := d.git
	files, err := intent.ReadFiles(j.checkout.Directory())
	must(t, err)
	files["somewhere.yaml"] = sectionYAML(t, "machine", "New worker")
	j.checkout, err = j.checkout.Checkpoint(t.Context(), d.current, files, "Declare a new worker")
	must(t, err)
	d.remote.head = j.checkout.Revision()
	d.restart(t, answers("", "arm-pin", "192.168.10.11"))
	withWorker(t, d)
	if _, err = d.run(t.Context()); err == nil || d.remote.writes != 4 {
		t.Fatal("accepted LAN as public NAT source")
	}
	d.restart(t, answers(append(workerAnswers()[:4], "")...))
	if _, err = d.run(t.Context()); !errors.Is(err, errCancelled) || d.current.Cluster.Trust.Pending != intent.Prepared {
		t.Fatal("did not preserve Debian", err)
	}
	// Lose the first dispatch after the existing members admitted the worker.
	dispatch := d.ops.boot
	d.ops.boot = func(context.Context, debian.RAMBootRequest, []byte) error { return debian.ErrStaging }
	d.restart(t, answers(workerAnswers()[4:7]...))
	if _, err = d.run(t.Context()); !errors.Is(err, debian.ErrStaging) || d.current.Cluster.Trust.Pending != intent.Installing {
		t.Fatal("worker staging failure lost its reservation", err)
	}
	d.ops.peers = func(context.Context, intent.Config, string, peering.Review) error {
		t.Fatal("replayed peer admission")
		return nil
	}
	members, joined := d.ops.members, d.ops.joined
	verified := false
	d.ops.members = func(ctx context.Context, c intent.Config, dir string) error {
		verified = true
		return members(ctx, c, dir)
	}
	d.ops.boot = func(ctx context.Context, req debian.RAMBootRequest, key []byte) error {
		if !verified {
			t.Fatal("worker retry before verifying existing peers")
		}
		return dispatch(ctx, req, key)
	}
	d.ops.joined = func(context.Context, intent.Config, string) (string, error) { return "", errCheckpoint }
	d.restart(t, answers("retry erase arm /dev/vda"))
	if _, err = d.run(t.Context()); !errors.Is(err, errCheckpoint) || !verified || d.current.Cluster.Trust.Pending != intent.Installing {
		t.Fatal("worker retry omitted membership verification or lost the checkpoint", err)
	}
	d.ops.joined = joined
	d.restart(t, answers("bind arm"))
	_, err = d.run(t.Context())
	must(t, err)
	checkWorker(t, d, true)
	if d.current.Cluster.Trust != trust {
		t.Fatal("worker changed original authority")
	}
}
