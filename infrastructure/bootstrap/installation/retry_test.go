package installation

import (
	"bytes"
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
	"github.com/theking90000/chomage/infrastructure/machines/debian"
	"github.com/theking90000/chomage/infrastructure/machines/maintenance"
	"github.com/theking90000/chomage/integrations/gitaccess"
)

const (
	checkDebian = "check debian beacon"
	retryDebian = "retry boot beacon"
)

func interruptedBoot(t *testing.T) *drill {
	t.Helper()
	d := simulate(t)
	must(t, d.enroll(t.Context()))
	// Crash immediately after publishing the reservation, before dispatch.
	must(t, d.advance(t.Context(), intent.Booting, ""))
	return d
}

func TestBootRecoveryRequiresConsoleAndFreshApproval(t *testing.T) {
	d := interruptedBoot(t)
	d.restart(t, answers())
	original := d.remote.head
	inspect := d.ops.inspect
	for _, tt := range []struct {
		name   string
		input  []string
		reads  int
		want   error
		change func(*debian.Facts)
	}{
		{"stop", []string{""}, 0, errCancelled, nil},
		{"missing boot ID", []string{checkDebian, ""}, 0, errCancelled, nil},
		{"invalid boot ID", []string{checkDebian, retryDebian}, 0, errCancelled, nil},
		{"wrong boot ID", []string{checkDebian, installedID}, 1, debian.ErrIdentity, nil},
		{"original approval", []string{checkDebian, debianID, "boot beacon"}, 1, errCancelled, nil},
		{"cancel", []string{checkDebian, debianID, ""}, 1, errCancelled, nil},
		{"new host", nil, 1, debian.ErrIdentity, func(f *debian.Facts) { f.SSHHostKey = "" }},
		{"new source", nil, 1, debian.ErrIdentity, func(f *debian.Facts) { f.SSHPeerIPv4 = "198.51.100.41" }},
		{"outstanding guard", nil, 1, debian.ErrPrerequisite, func(f *debian.Facts) { f.HandoffGuard = "1:42" }},
		{"kernel loaded", nil, 1, debian.ErrPrerequisite, func(f *debian.Facts) { f.KexecLoaded = true }},
		{"shutdown pending", nil, 1, debian.ErrPrerequisite, func(f *debian.Facts) { f.BootIdle = false }},
		{"late contender", nil, 2, debian.ErrPrerequisite, func(f *debian.Facts) { f.HandoffGuard = "1:43" }},
		{"late reboot", nil, 2, debian.ErrIdentity, func(f *debian.Facts) { f.BootID = installedID }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			reads := 0
			d.ops.inspect = func(ctx context.Context, target debian.Target, key []byte) (debian.Facts, error) {
				f, err := inspect(ctx, target, key)
				reads++
				if tt.change != nil && reads == tt.reads {
					tt.change(&f)
				}
				return f, err
			}
			d.ui = answers(tt.input...)
			if tt.input == nil {
				d.ui = answers(checkDebian, debianID, retryDebian)
			}
			if err := d.install(t.Context()); !errors.Is(err, tt.want) || reads != tt.reads ||
				d.remote.head != original || d.git.checkout.Revision() != original ||
				d.remote.writes != 3 || len(d.effects) != 0 {
				t.Fatal("unsafe or unexpected recovery", err, reads)
			}
		})
	}
}

func TestMaintenanceFailureCannotTriggerBootRecovery(t *testing.T) {
	d := interruptedBoot(t)
	d.restart(t, answers("console", checkDebian, debianID, retryDebian))
	d.ops.maintenance = func(context.Context, intent.Config, string) (maintenance.Facts, error) {
		return maintenance.Facts{}, maintenance.ErrIdentity
	}
	d.ops.inspect = func(context.Context, debian.Target, []byte) (debian.Facts, error) {
		t.Fatal("automatic SSH fallback")
		return debian.Facts{}, nil
	}
	if _, err := d.run(t.Context()); !errors.Is(err, maintenance.ErrIdentity) || len(d.effects) != 0 || d.remote.writes != 3 {
		t.Fatal("maintenance failure changed the checkpoint", err)
	}
}

func TestUnusedBootApprovalExpiresOnFailure(t *testing.T) {
	d := interruptedBoot(t)
	d.restart(t, answers(checkDebian, debianID, retryDebian))
	var unused func(context.Context) error
	d.ops.boot = func(_ context.Context, req debian.RAMBootRequest, _ []byte) error {
		unused = req.VerifyReservation
		return debian.ErrStaging
	}
	if _, err := d.run(t.Context()); !errors.Is(err, debian.ErrStaging) || len(d.effects) != 0 || d.remote.writes != 4 {
		t.Fatal("staging failure retried or lost the checkpoint", err)
	}
	if unused == nil || !errors.Is(unused(t.Context()), errRevision) {
		t.Fatal("unused approval survived an interrupted attempt")
	}
}

func TestBootRecoveryDoesNotReusePublicationOrConsent(t *testing.T) {
	d := interruptedBoot(t)
	first := d.remote.head
	d.restart(t, answers(checkDebian, debianID, retryDebian))
	d.remote.fail = true
	if _, err := d.run(t.Context()); err == nil || d.remote.head != first || len(d.effects) != 0 {
		t.Fatal("booted with an unconfirmed renewal", err)
	}
	second := d.git.checkout.Revision()
	if second == first {
		t.Fatal("missing local reservation")
	}
	d.remote.fail = false
	d.restart(t, answers("publish synthetic", ""))
	if _, err := d.run(t.Context()); !errors.Is(err, errCancelled) || d.remote.head != second || len(d.effects) != 0 {
		t.Fatal("publication on restart authorized the previous handoff", err)
	}
	d.restart(t, answers(checkDebian, debianID, retryDebian, checkDebian))
	var out bytes.Buffer
	d.ui.out = &out
	boot := d.ops.boot
	d.ops.boot = func(ctx context.Context, req debian.RAMBootRequest, key []byte) error {
		if d.remote.head == second || d.remote.head == first || req.ExpectedBootID != debianID {
			t.Fatal("reused a previous reservation")
		}
		must(t, boot(ctx, req, key))
		if err := req.VerifyReservation(ctx); !errors.Is(err, errRevision) {
			t.Fatal("reused a consumed approval")
		}
		return nil
	}
	if _, err := d.run(t.Context()); !errors.Is(err, errCancelled) || !slices.Equal(d.effects, []string{"boot"}) ||
		d.current.Cluster.Trust.Pending != intent.Booting || strings.Count(out.String(), checkDebian) != 1 ||
		!slices.Equal(d.published, []string{"", intent.Prepared, intent.Booting, intent.Booting, intent.Booting}) {
		t.Fatal("wrong number of reservations or dispatches", err, d.effects, d.published)
	}
	must(t, d.keys.Verify(d.git.checkout.Directory(), d.current))
}

func TestBootRecoveryAfterReturnToDebian(t *testing.T) {
	d := simulate(t)
	boot := d.ops.boot
	d.ops.boot = func(ctx context.Context, req debian.RAMBootRequest, key []byte) error {
		must(t, boot(ctx, req, key))
		return debian.ErrHandoffUnconfirmed
	}
	if _, err := d.run(t.Context()); !errors.Is(err, debian.ErrHandoffUnconfirmed) {
		t.Fatal("lost the ambiguous first handoff", err)
	}
	d.ops.boot = boot
	inspect := d.ops.inspect
	d.restart(t, answers(checkDebian, debianID, retryDebian))
	d.ops.inspect = func(ctx context.Context, target debian.Target, key []byte) (debian.Facts, error) {
		f, err := inspect(ctx, target, key)
		f.HandoffGuard = "1:42"
		return f, err
	}
	if _, err := d.run(t.Context()); !errors.Is(err, debian.ErrPrerequisite) || d.remote.writes != 3 || !slices.Equal(d.effects, []string{"boot"}) {
		t.Fatal("replayed an ambiguous write on the same boot", err)
	}
	const fresh = "78591405-c5b9-453b-a553-186dc2b343a5"
	d.restart(t, answers(checkDebian, fresh, retryDebian, "console", "erase beacon /dev/vda", "initialize synthetic", "bind synthetic"))
	d.ops.inspect = func(ctx context.Context, target debian.Target, key []byte) (debian.Facts, error) {
		f, err := inspect(ctx, target, key)
		f.BootID = fresh
		return f, err
	}
	c, err := d.run(t.Context())
	must(t, err)
	if c.Cluster.Trust.SystemUID != systemUID || d.debianBoot != fresh ||
		!slices.Equal(d.effects, []string{"boot", "boot", "disk", "etcd"}) ||
		!slices.Equal(d.published, []string{"", intent.Prepared, intent.Booting, intent.Booting, intent.Installing, intent.StartingEtcd, ""}) {
		t.Fatal("unexpected recovery sequence", d.effects, d.published)
	}
	if err := d.ramBoot(t.Context(), fresh); !errors.Is(err, errCancelled) {
		t.Fatal("re-entered RAM boot after completion")
	}
}

func TestCompetingBootReservationStopsStagedHandoff(t *testing.T) {
	d := interruptedBoot(t)
	d.restart(t, answers(checkDebian, debianID, retryDebian))
	boot := d.ops.boot
	d.ops.boot = func(ctx context.Context, req debian.RAMBootRequest, key []byte) error {
		// A second independent checkout has seen our freshly published
		// reservation. It publishes its own before our final dispatch check.
		other := t.TempDir()
		must(t, os.CopyFS(other, os.DirFS(d.git.checkout.Directory())))
		repo, err := gitaccess.OpenCheckout(ctx, other, d.current)
		must(t, err)
		session, err := profile.Open(other, d.current)
		must(t, err)
		defer session.Close()
		ring, err := session.RenewBoot(d.current)
		must(t, err)
		competitor := journal{checkout: repo, remote: d.remote}
		d.remote.after = nil
		must(t, competitor.record(ctx, d.current, d.current, ring))
		if d.remote.head == d.git.checkout.Revision() {
			t.Fatal("competing reservation had identical revision")
		}
		return boot(ctx, req, key)
	}
	if _, err := d.run(t.Context()); !errors.Is(err, errRevision) || len(d.effects) != 0 || d.remote.writes != 5 {
		t.Fatal("dispatched after a competing reservation", err, d.effects)
	}
}
