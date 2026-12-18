package installation

import (
	"context"
	"errors"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/machines/debian"
)

func TestDebianDriftBeforeReservation(t *testing.T) {
	d := simulate(t)
	must(t, d.enroll(t.Context()))
	inspect := d.ops.inspect
	for name, change := range map[string]func(*debian.Facts){
		"reboot":       func(f *debian.Facts) { f.BootID = installedID },
		"host":         func(f *debian.Facts) { f.SSHHostKey = "" },
		"link":         func(f *debian.Facts) { f.Link.Name = "eth1" },
		"prefix":       func(f *debian.Facts) { f.Link.PrefixLength = 23 },
		"route":        func(f *debian.Facts) { f.Link.Routes[0].Metric++ },
		"gateway":      func(f *debian.Facts) { f.Link.Gateway = "192.0.2.2"; f.Link.Routes[0].Gateway = f.Link.Gateway },
		"partition":    func(f *debian.Facts) { f.Partitions[0].Label = "changed" },
		"file loading": func(f *debian.Facts) { f.KexecFileConfigured = false },
	} {
		t.Run(name, func(t *testing.T) {
			d.ui = answers("erase beacon /dev/vda")
			reads := 0
			d.ops.inspect = func(ctx context.Context, pin debian.Target, private []byte) (debian.Facts, error) {
				if pin.Link != "ens3" {
					t.Fatal("missing provisioning link pin")
				}
				f, err := inspect(ctx, pin, private)
				reads++
				if reads == 2 {
					change(&f)
				}
				return f, err
			}
			err := d.boot(t.Context())
			if err == nil || reads != 2 || d.remote.writes != 2 || d.current.Cluster.Trust.Pending != intent.Prepared || len(d.effects) != 0 {
				t.Fatal("reserved boot despite inventory drift", err)
			}
		})
	}
}

func TestApprovedRequestSurvivesReservation(t *testing.T) {
	d := simulate(t)
	calls := 0
	d.ops.boot = func(ctx context.Context, req debian.RAMBootRequest, key []byte) error {
		calls++
		if len(req.MachineConfig) == 0 {
			t.Fatal("missing embedded configuration")
		}
		if d.current.Cluster.Trust.Pending != intent.Installing || req.Target.Link != "ens3" {
			t.Fatal("unexpected provisioning snapshot")
		}
		f, err := d.ops.inspect(ctx, req.Target, key)
		must(t, err)
		must(t, req.Preflight(f))
		f.Link.PrefixLength = 23
		return req.Preflight(f)
	}
	if _, err := d.run(t.Context()); !errors.Is(err, debian.ErrIdentity) || calls != 1 || d.remote.writes != 3 ||
		d.current.Cluster.Trust.Pending != intent.Installing || len(d.effects) != 0 {
		t.Fatal("lost the authorized network or retried a reserved handoff", err)
	}
}
