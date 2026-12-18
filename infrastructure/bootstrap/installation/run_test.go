package installation

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/artifacts"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
	"github.com/theking90000/chomage/infrastructure/machines/commission"
	"github.com/theking90000/chomage/infrastructure/machines/debian"
	"github.com/theking90000/chomage/infrastructure/machines/maintenance"
)

const (
	debianID      = "78591401-c5b9-453b-a553-186dc2b343a5"
	maintenanceID = "78591402-c5b9-453b-a553-186dc2b343a5"
	installedID   = "78591403-c5b9-453b-a553-186dc2b343a5"
	systemUID     = "78591404-c5b9-453b-a553-186dc2b343a5"
)

func authorized() terminal {
	return answers("", "192.0.2.10", "", "no", "publish synthetic", "provider", "enroll beacon", "boot beacon", "console", "erase beacon /dev/vda", "initialize synthetic", "bind synthetic")
}

type drill struct {
	*installer
	remote    *upstreamStub
	effects   []string
	published []string
}

func simulate(t *testing.T) *drill {
	t.Helper()
	if _, err := exec.LookPath("talosctl"); err != nil {
		t.Skip("requires local talosctl")
	}
	c, s, j, remote := fixture(t)
	d := &drill{installer: &installer{current: c, keys: s, git: j, ui: authorized()}, remote: remote}
	m := machine(t)
	release, err := artifacts.Select(c.Cluster.Talos, m.Arch)
	must(t, err)
	key := s.MachineSSH()
	t.Cleanup(func() { clear(key) })
	verify := func(phase string) {
		t.Helper()
		if remote.head != j.checkout.Revision() {
			t.Fatal("effect authorized before the independent remote readback")
		}
		f, err := intent.ReadFiles(j.checkout.Directory())
		must(t, err)
		stored, err := f.Draft()
		must(t, err)
		if stored.Cluster.Trust.Pending != phase || !reflect.DeepEqual(stored.Machines["beacon"], m) {
			t.Fatal("operation out of order or retargeted")
		}
		must(t, d.keys.Verify(j.checkout.Directory(), stored))
	}
	remote.after = func() {
		files, e := intent.ReadFiles(j.checkout.Directory())
		must(t, e)
		stored, e := files.Draft()
		must(t, e)
		d.published = append(d.published, stored.Cluster.Trust.Pending)
	}
	d.ops.probe = offeredHost(t, m.Address, 22, m.Provisioning.HostKey)
	d.ops.host = func(_ context.Context, ip string, port uint16, pin string) (string, error) {
		if ip != m.Address || port != 22 || pin != "provider" {
			t.Fatal("incorrect host verification")
		}
		return m.Provisioning.HostKey, nil
	}
	d.ops.inspect = func(_ context.Context, pin debian.Target, private []byte) (debian.Facts, error) {
		if pin.Address != m.Address || pin.HostKey != m.Provisioning.HostKey || pin.User != "debian" || !bytes.Equal(key, private) {
			t.Fatal("unexpected SSH access")
		}
		return debian.Facts{OSID: "debian", Version: "13", Arch: m.Arch, Firmware: m.Firmware, Hypervisor: "kvm", Identity: m.Identity,
			SSHHostKey: pin.HostKey, SSHPort: pin.Port, SSHUser: pin.User,
			BootID: debianID, SSHPeerIPv4: "198.51.100.40", RootPartition: "/dev/vda1", MemoryBytes: 2 << 30, AvailableBytes: 1500 << 20,
			KexecConfigured: true, KexecFileConfigured: true, Lockdown: "none", SecureBoot: "not-applicable",
			HandoffGuard: "clear", BootIdle: true,
			Partitions: []debian.Partition{{Type: "0x83", Path: "/dev/vda1", Mountpoints: []string{"/"}}},
			Link: debian.Link{Name: "ens3", MTU: 1500, Address: m.Address, MAC: m.Identity.MAC, PrefixLength: 24, Gateway: "192.0.2.1",
				Routes: []debian.Route{{Destination: "0.0.0.0/0", Gateway: "192.0.2.1", Source: m.Address}}}}, nil
	}
	d.ops.fetch = func(_ context.Context, r artifacts.Release) (string, error) {
		phase := d.current.Cluster.Trust.Pending
		if phase != intent.Prepared && phase != intent.Booting {
			t.Fatal("fetched outside a boot authorization")
		}
		verify(phase)
		if release != r {
			t.Fatal("wrong platform release")
		}
		return "/synthetic", nil
	}
	d.ops.boot = func(ctx context.Context, req debian.RAMBootRequest, private []byte) error {
		if err := req.VerifyReservation(ctx); err != nil {
			return err
		}
		verify(intent.Booting)
		if req.Target != target(m) || req.ExpectedBootID != d.debianBoot || !intent.UUID(d.debianBoot) ||
			req.CacheDir != "/synthetic" || !bytes.Equal(key, private) {
			t.Fatal("changed boot request")
		}
		d.effects = append(d.effects, "boot")
		return nil
	}
	d.ops.maintenance = func(_ context.Context, c intent.Config, pin string) (maintenance.Facts, error) {
		if c.Cluster.Trust.Pending != intent.Booting || pin != "console" {
			t.Fatal("wrong maintenance pin or checkpoint")
		}
		return maintenance.Facts{Name: "beacon", Identity: m.Identity, BootID: maintenanceID, Link: "ens3", AdminIPv4: m.Provisioning.AdminIPv4, Address: m.Address, PrefixLength: 24, Partitions: 3, Gateway: "192.0.2.1"}, nil
	}
	d.ops.install = func(ctx context.Context, c intent.Config, pin string, raw []byte, approval maintenance.Approval) error {
		if approval.Verify == nil || approval.Facts.BootID != maintenanceID || approval.Facts.Identity != m.Identity {
			t.Fatal("missing approved inspection")
		}
		if err := approval.Verify(ctx); err != nil {
			return err
		}
		verify(intent.Installing)
		if pin != "console" {
			t.Fatal("lost the independent maintenance pin")
		}
		must(t, talosconfig.VerifySingle(c, release.Installer, raw))
		d.effects = append(d.effects, "disk")
		return nil
	}
	d.ops.check = func(_ context.Context, c intent.Config, dir string) (proof, error) {
		verify(intent.Installing)
		if c.Cluster.Trust.Pending != intent.Installing {
			t.Fatal("incorrect pre-bootstrap phase")
		}
		for _, name := range []string{"talosconfig", "kubeconfig"} {
			info, err := os.Stat(filepath.Join(dir, name))
			must(t, err)
			if info.Mode().Perm() != 0600 {
				t.Fatal("incorrect client permissions")
			}
		}
		return proof{boot: installedID, start: func(ctx context.Context, c intent.Config, check func(context.Context) error) error {
			if err := check(ctx); err != nil {
				return err
			}
			verify(intent.StartingEtcd)
			if c.Cluster.Trust.Pending != intent.StartingEtcd {
				t.Fatal("missing durable transition")
			}
			d.effects = append(d.effects, "etcd")
			return nil
		}}, nil
	}
	d.ops.ready = func(_ context.Context, c intent.Config, _ string) (string, error) {
		verify(intent.StartingEtcd)
		return systemUID, nil
	}
	return d
}

func (d *drill) restart(t *testing.T, ui terminal) {
	t.Helper()
	d.keys.Close()
	dir := d.git.checkout.Directory()
	f, err := intent.ReadFiles(dir)
	must(t, err)
	c, err := f.Draft()
	must(t, err)
	s, err := profile.OpenInstallation(t.Context(), dir, c, nil)
	must(t, err)
	t.Cleanup(s.Close)
	d.installer = &installer{current: c, keys: s, git: d.git, ui: ui, ops: d.ops}
}

func (d *drill) checkResult(t *testing.T, created bool) {
	t.Helper()
	stages := []string{intent.Prepared, intent.Booting, intent.Installing, intent.StartingEtcd, ""}
	if created {
		stages = append([]string{""}, stages...)
	}
	if !reflect.DeepEqual(d.effects, []string{"boot", "disk", "etcd"}) ||
		!reflect.DeepEqual(d.published, stages) {
		t.Fatalf("unexpected effects %v or checkpoints %v", d.effects, d.published)
	}
	if d.current.Cluster.Trust.SystemUID != systemUID || d.remote.writes != len(stages) {
		t.Fatal("incorrect final binding")
	}
	must(t, d.current.Validate())
	must(t, d.git.verify(t.Context(), d.current))
	must(t, d.keys.Verify(d.git.checkout.Directory(), d.current))
	if _, err := Next(d.current); err == nil {
		t.Fatal("bound cluster entered installer")
	}
}

func TestOneCommandFromEmptyInventory(t *testing.T) {
	d := simulate(t)
	var out bytes.Buffer
	d.ui.out = &out
	got, err := d.run(t.Context())
	must(t, err)
	d.checkResult(t, true)
	if got.Cluster.Trust.SystemUID != systemUID || strings.Contains(out.String(), "PRIVATE KEY") || strings.Contains(out.String(), "ENCRYPTED FILE") {
		t.Fatal("invalid result or secret in transcript")
	}
}

func TestDiskRequiresCurrentGitAtDispatch(t *testing.T) {
	d := simulate(t)
	install := d.ops.install
	var captured func(context.Context) error
	d.ops.install = func(ctx context.Context, c intent.Config, pin string, raw []byte, approval maintenance.Approval) error {
		captured = approval.Verify
		head := d.remote.head
		d.remote.head = strings.Repeat("a", 40)
		err := install(ctx, c, pin, raw, approval)
		d.remote.head = head
		return err
	}
	if _, err := d.run(t.Context()); !errors.Is(err, errRevision) || d.current.Cluster.Trust.Pending != intent.Installing || !reflect.DeepEqual(d.effects, []string{"boot"}) {
		t.Fatal("sent disk request with superseded reservation", err, d.effects)
	}
	if captured == nil || !errors.Is(captured(t.Context()), errRevision) {
		t.Fatal("reused a disk approval after failure")
	}
}

func TestEtcdRequiresCurrentGitAtDispatch(t *testing.T) {
	d := simulate(t)
	check := d.ops.check
	d.ops.check = func(ctx context.Context, c intent.Config, dir string) (proof, error) {
		p, err := check(ctx, c, dir)
		start := p.start
		p.start = func(ctx context.Context, c intent.Config, verify func(context.Context) error) error {
			d.remote.head = strings.Repeat("a", 40)
			return start(ctx, c, verify)
		}
		return p, err
	}
	if _, err := d.run(t.Context()); !errors.Is(err, errRevision) || d.current.Cluster.Trust.Pending != intent.StartingEtcd || !reflect.DeepEqual(d.effects, []string{"boot", "disk"}) {
		t.Fatal("sent etcd request with superseded reservation", err, d.effects)
	}
}

func TestUnknownResultsNeverReplayAnOperation(t *testing.T) {
	d := simulate(t)
	boot := d.ops.boot
	d.ops.boot = func(ctx context.Context, r debian.RAMBootRequest, k []byte) error {
		must(t, boot(ctx, r, k))
		return debian.ErrHandoffUnconfirmed
	}
	if _, err := d.run(t.Context()); !errors.Is(err, debian.ErrHandoffUnconfirmed) {
		t.Fatal("lost ambiguous handoff", err)
	}
	d.restart(t, answers("console", "erase beacon /dev/vda"))
	install := d.ops.install
	d.ops.install = func(ctx context.Context, c intent.Config, pin string, raw []byte, approval maintenance.Approval) error {
		must(t, install(ctx, c, pin, raw, approval))
		return maintenance.ErrApplyUnconfirmed
	}
	check := d.ops.check
	d.ops.check = func(context.Context, intent.Config, string) (proof, error) { return proof{}, commission.ErrEvidence }
	if _, err := d.run(t.Context()); !errors.Is(err, commission.ErrEvidence) {
		t.Fatal("wrong disk continuation", err)
	}
	d.restart(t, answers("initialize synthetic"))
	d.ops.check = func(ctx context.Context, c intent.Config, dir string) (proof, error) {
		p, e := check(ctx, c, dir)
		start := p.start
		p.start = func(ctx context.Context, c intent.Config, verify func(context.Context) error) error {
			must(t, start(ctx, c, verify))
			return commission.ErrAmbiguous
		}
		return p, e
	}
	ready := d.ops.ready
	d.ops.ready = func(context.Context, intent.Config, string) (string, error) { return "", commission.ErrEvidence }
	if _, err := d.run(t.Context()); !errors.Is(err, commission.ErrEvidence) {
		t.Fatal("wrong etcd continuation", err)
	}
	d.restart(t, answers("bind synthetic"))
	d.ops.ready = ready
	_, err := d.run(t.Context())
	must(t, err)
	d.checkResult(t, true)
}

func TestNoDisruptiveEffectBeforeReadback(t *testing.T) {
	d := simulate(t)
	after := d.remote.after
	d.remote.after = func() {
		after()
		if d.remote.writes == 3 {
			d.remote.head = strings.Repeat("a", 40)
		}
	}
	if _, err := d.run(t.Context()); !errors.Is(err, errRevision) || len(d.effects) != 0 {
		t.Fatal("boot before publication confirmation", err)
	}
}

func TestNoDiskEffectAfterIdentityDrift(t *testing.T) {
	d := simulate(t)
	observe := d.ops.maintenance
	count := 0
	d.ops.maintenance = func(ctx context.Context, c intent.Config, pin string) (maintenance.Facts, error) {
		f, err := observe(ctx, c, pin)
		count++
		if count == 2 {
			f.BootID = installedID
		}
		return f, err
	}
	if _, err := d.run(t.Context()); !errors.Is(err, maintenance.ErrIdentity) || !reflect.DeepEqual(d.effects, []string{"boot"}) {
		t.Fatal("disk effect after a boot change", err)
	}
}

func TestCancellationAndPending(t *testing.T) {
	d := simulate(t)
	d.ui = answers("", "192.0.2.10", "", "no", "")
	if _, err := d.run(t.Context()); !errors.Is(err, errCancelled) || d.remote.writes != 0 || len(d.effects) != 0 {
		t.Fatal("enrollment continued after refusal")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := observeUntilReady(ctx, func(context.Context) (int, error) { return 0, commission.ErrPending }); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("unbounded pending reads")
	}
	var reads int
	if _, err := observeUntilReady(t.Context(), func(context.Context) (int, error) { reads++; return 0, io.ErrUnexpectedEOF }); !errors.Is(err, io.ErrUnexpectedEOF) || reads != 1 {
		t.Fatal("retried a permanent failure")
	}
}
