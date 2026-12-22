package observe

import (
	"errors"
	"strings"
	"testing"

	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
)

func TestCordonPreservesReadiness(t *testing.T) {
	c, f := newFake(t)
	replaceMember(t, f.ks, nodesPath, `"status":{`, `"spec":{"unschedulable":true},"status":{`)
	d := discover(t.Context(), f, c)
	m := d.State.Machines["beacon"]
	if m.Phase != reconcile.Installed || m.Ready == nil || !*m.Ready || !m.Cordoned || len(d.Issues) != 0 {
		t.Fatal("lost node identity or readiness during maintenance", m, d.Issues)
	}
	p := reconcile.Compare(c, d.State)
	if len(p.Blockers) != 1 || p.Blockers[0].Target != "beacon" || p.Blockers[0].Code != "cordoned" || p.AllowsFlux(c, d.State) {
		t.Fatal("expected only a scheduling blocker", p)
	}
	replaceMember(t, f.ks, nodesPath, `"unschedulable":true`, `"unschedulable":false`)
	d = discover(t.Context(), f, c)
	if d.State.Machines["beacon"].Cordoned || !reconcile.Compare(c, d.State).Converged() {
		t.Fatal("maintenance did not clear on the next observation")
	}
}

func TestAdmissionChecksIdentityBeforeCordon(t *testing.T) {
	c := memberIntent(t, instance.Prepared)
	prior, _ := memberViews(t, c)
	check := buildCheck(t, c, nil)
	for _, tc := range []struct{ name, from, to, reason string }{
		{"maintenance", "", "", "cordoned"},
		{"UUID", prior.Machines["east"].Identity.UUID, westBoot, "node identity"},
		{"boot", "7127637a-7789-4bb3-b366-000000000002", westBoot, "boot identity"},
		{"address", eastIP, westIP, "node identity"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := memberTranscript(t, prior)
			const east = `"metadata":{"name":"talos-east"`
			replaceMember(t, f.kubeData, nodesPath, east, `"spec":{"unschedulable":true},`+east)
			if tc.from != "" {
				replaceMember(t, f.kubeData, nodesPath, tc.from, tc.to)
			}
			boot, err := check.observe(t.Context(), f)
			if boot != "" || !errors.Is(err, errMembers) || !strings.Contains(err.Error(), tc.reason) {
				t.Fatal("wrong admission decision", boot, err)
			}
			if tc.from == "" && (!strings.Contains(err.Error(), "east") || !strings.Contains(err.Error(), "scheduling") || strings.Contains(err.Error(), "identity")) {
				t.Fatal("expected a named maintenance diagnostic", err)
			}
		})
	}
}
