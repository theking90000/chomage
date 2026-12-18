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
	"github.com/theking90000/chomage/infrastructure/machines/commission"
	"github.com/theking90000/chomage/infrastructure/machines/debian"
	"github.com/theking90000/chomage/integrations/gitaccess"
)

const retryDebian = "retry erase beacon /dev/vda"

func interruptedInstall(t *testing.T) *drill {
	t.Helper()
	d := simulate(t)
	must(t, d.enroll(t.Context()))
	// Crash immediately after publishing the reservation, before dispatch.
	must(t, d.advance(t.Context(), intent.Installing, ""))
	return d
}

func TestRetryRequiresPinnedDebianAndFreshApproval(t *testing.T) {
	d := interruptedInstall(t)
	d.restart(t, answers())
	original := d.remote.head
	inspect := d.ops.inspect
	for _, tt := range []struct {
		name, answer string
		reads        int
		want         error
		change       func(*debian.Facts)
	}{
		{"missing boot ID", retryDebian, 1, debian.ErrIdentity, func(f *debian.Facts) { f.BootID = "" }},
		{"different boot", retryDebian, 2, debian.ErrIdentity, func(f *debian.Facts) { f.BootID = installedID }},
		{"original approval", "erase beacon /dev/vda", 2, errCancelled, nil},
		{"wrong disk", "retry erase beacon /dev/vdb", 2, errCancelled, nil},
		{"cancel", "", 2, errCancelled, nil},
		{"new host", retryDebian, 2, debian.ErrIdentity, func(f *debian.Facts) { f.SSHHostKey = "" }},
		{"new source", retryDebian, 2, debian.ErrIdentity, func(f *debian.Facts) { f.SSHPeerIPv4 = "198.51.100.41" }},
		{"outstanding guard", retryDebian, 2, debian.ErrPrerequisite, func(f *debian.Facts) { f.HandoffGuard = "1:42" }},
		{"kernel loaded", retryDebian, 2, debian.ErrPrerequisite, func(f *debian.Facts) { f.KexecLoaded = true }},
		{"shutdown pending", retryDebian, 2, debian.ErrPrerequisite, func(f *debian.Facts) { f.BootIdle = false }},
		{"late contender", retryDebian, 3, debian.ErrPrerequisite, func(f *debian.Facts) { f.HandoffGuard = "1:43" }},
		{"late reboot", retryDebian, 3, debian.ErrIdentity, func(f *debian.Facts) { f.BootID = installedID }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			reads := 0
			d.ops.inspect = func(ctx context.Context, pin debian.Target, key []byte) (debian.Facts, error) {
				f, err := inspect(ctx, pin, key)
				reads++
				if tt.change != nil && reads == tt.reads {
					tt.change(&f)
				}
				return f, err
			}
			d.ui = answers(tt.answer)
			if err := d.resume(t.Context()); !errors.Is(err, tt.want) || reads != tt.reads || d.remote.head != original || d.git.checkout.Revision() != original || d.remote.writes != 3 || len(d.effects) != 0 {
				t.Fatal("unsafe or unexpected retry", err, reads)
			}
		})
	}
}

func TestFailedDebianProbeOnlyObservesTalos(t *testing.T) {
	d := interruptedInstall(t)
	for _, failure := range []error{debian.ErrUnreachable, debian.ErrAuthentication, debian.ErrIdentity} {
		d.restart(t, answers(retryDebian))
		probes, reads := 0, 0
		d.ops.inspect = func(context.Context, debian.Target, []byte) (debian.Facts, error) {
			probes++
			return debian.Facts{}, failure
		}
		d.ops.check = func(context.Context, intent.Config, string) (proof, error) {
			reads++
			return proof{}, commission.ErrEvidence
		}
		if _, err := d.run(t.Context()); !errors.Is(err, commission.ErrEvidence) || reads != 1 || probes != 1 || len(d.effects) != 0 || d.remote.writes != 3 {
			t.Fatal("failed SSH probe must only observe Talos", failure, err, probes, reads)
		}
	}
}

func TestUnusedBootApprovalExpiresOnFailure(t *testing.T) {
	d := interruptedInstall(t)
	d.restart(t, answers(retryDebian))
	var unused func(context.Context) error
	var material []byte
	d.ops.boot = func(_ context.Context, req debian.RAMBootRequest, _ []byte) error {
		unused = req.VerifyReservation
		material = req.MachineConfig
		return debian.ErrStaging
	}
	if _, err := d.run(t.Context()); !errors.Is(err, debian.ErrStaging) || len(d.effects) != 0 || d.remote.writes != 4 {
		t.Fatal("staging failure retried or lost the checkpoint", err)
	}
	if len(material) == 0 || !bytes.Equal(material, make([]byte, len(material))) {
		t.Fatal("did not clear private configuration after failure")
	}
	if unused == nil || !errors.Is(unused(t.Context()), errRevision) {
		t.Fatal("unused approval survived an interrupted attempt")
	}
}

func TestBootRecoveryDoesNotReusePublicationOrConsent(t *testing.T) {
	d := interruptedInstall(t)
	first := d.remote.head
	d.restart(t, answers(retryDebian))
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
	d.restart(t, answers(retryDebian, ""))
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
	if _, err := d.run(t.Context()); !errors.Is(err, errCancelled) || !slices.Equal(d.effects, []string{"install"}) ||
		d.current.Cluster.Trust.Pending != intent.Installing || strings.Count(out.String(), retryDebian) != 1 ||
		!slices.Equal(d.published, []string{"", intent.Prepared, intent.Installing, intent.Installing, intent.Installing}) {
		t.Fatal("wrong number of reservations or dispatches", err, d.effects, d.published)
	}
	must(t, d.keys.Verify(d.git.checkout.Directory(), d.current))
}

func TestRetryAfterReturnToDebian(t *testing.T) {
	d := interruptedInstall(t)
	const fresh = "78591405-c5b9-453b-a553-186dc2b343a5"
	inspect := d.ops.inspect
	d.restart(t, answers(retryDebian, "initialize synthetic", "bind synthetic"))
	d.ops.inspect = func(ctx context.Context, pin debian.Target, key []byte) (debian.Facts, error) {
		f, err := inspect(ctx, pin, key)
		f.BootID = fresh
		return f, err
	}
	c, err := d.run(t.Context())
	must(t, err)
	if c.Cluster.Trust.SystemUID != systemUID || d.debianBoot != fresh ||
		!slices.Equal(d.effects, []string{"install", "etcd"}) ||
		!slices.Equal(d.published, []string{"", intent.Prepared, intent.Installing, intent.Installing, intent.StartingEtcd, ""}) {
		t.Fatal("unexpected recovery sequence", d.effects, d.published)
	}
	if err := d.ramBoot(t.Context(), fresh); !errors.Is(err, errCancelled) {
		t.Fatal("re-entered RAM boot after completion")
	}
}

func TestCompetingBootReservationStopsStagedHandoff(t *testing.T) {
	d := interruptedInstall(t)
	d.restart(t, answers(retryDebian))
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
