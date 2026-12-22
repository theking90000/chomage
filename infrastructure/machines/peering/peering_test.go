package peering

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
)

const bootID = "2b6847c2-1108-4efb-82b8-c35fc0d368ad"

func content(host, phase string) []byte {
	return []byte(fmt.Sprintf("version: v1alpha1\nmachine: {type: worker}\ncluster: {name: %s, phase: %s}\n", host, phase))
}
func sum(t *testing.T, b []byte) [32]byte {
	t.Helper()
	v, err := talosconfig.ConfigDigest(b)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// The state machine below is independent of native generation. The profile
// and generator suites exercise real configurations for these transitions.
type rig struct {
	rollout
	c, prior          instance.Config
	nodes             map[string]snapshot
	events, consent   []string
	reject            string
	gitErr, healthErr error
}

func setup(t *testing.T) *rig {
	t.Helper()
	c := instance.Config{Cluster: instance.Cluster{Name: "example", Trust: instance.Trust{Joining: "arm", Pending: instance.Prepared}},
		Tunnel: &networkplan.ResolvedNetwork{Name: "backbone", Endpoint: "203.0.113.8:51820", Hub: "hub", Peers: map[string]networkplan.WireGuardPeer{
			"hub": {Address: "10.68.0.1"}, "edge": {Address: "10.68.0.2"}, "arm": {Address: "10.68.0.3"},
		}}, Machines: map[string]coreapi.Machine{"hub": {Address: "192.0.2.10", Identity: coreapi.Identity{UUID: bootID}}, "edge": {Address: "192.168.10.11", Identity: coreapi.Identity{UUID: bootID}}}}
	r := &rig{c: c, prior: c, nodes: map[string]snapshot{}}
	for _, h := range c.Names() {
		x := sum(t, content(h, "before"))
		r.nodes[h] = snapshot{boot: bootID, active: x, persistent: x}
	}
	r.Confirm = func(ctx context.Context, desc, phrase string) error {
		r.consent = append(r.consent, phrase)
		if r.reject == phrase {
			return errors.New("stop")
		}
		return ctx.Err()
	}
	r.Verify = func(ctx context.Context) error { return errors.Join(ctx.Err(), r.gitErr) }
	r.Plan = func(ctx context.Context, host string, raw []byte) (talosconfig.PeerChange, error) {
		return talosconfig.PeerChange{Previous: sum(t, raw), Desired: sum(t, content(host, "after")), Payload: content(host, "after")}, ctx.Err()
	}
	r.inspect = func(ctx context.Context, host string) (snapshot, []byte, error) {
		if _, ok := r.nodes[host]; !ok {
			t.Fatal("touched new worker")
		}
		raw := content(host, "before")
		if r.nodes[host].active == sum(t, content(host, "after")) {
			raw = content(host, "after")
		}
		return r.nodes[host], raw, ctx.Err()
	}
	r.apply = func(ctx context.Context, host string, payload []byte, step mode) error {
		n := r.nodes[host]
		digest := sum(t, payload)
		label := map[mode]string{preview: "dry", trial: "try", persist: "save"}[step]
		r.events = append(r.events, host+"/"+label)
		switch step {
		case preview:
		case trial:
			if n.active != n.persistent || n.active == digest {
				t.Fatal("duplicate or staged write")
			}
			n.active = digest
		case persist:
			if n.active != digest || n.persistent == digest {
				t.Fatal("persistent write without verified trial")
			}
			n.persistent = digest
		}
		r.nodes[host] = n
		return ctx.Err()
	}
	r.health = func(ctx context.Context, extended map[string]bool) error {
		if r.healthErr != nil {
			return r.healthErr
		}
		for host, n := range r.nodes {
			if extended[host] != (n.active == sum(t, content(host, "after"))) {
				return errConflict
			}
		}
		return ctx.Err()
	}
	return r
}
func (r *rig) runTest(t *testing.T) error { return r.run(t.Context(), r.c, r.prior) }
func TestOneHostAtATimeAndResume(t *testing.T) {
	r := setup(t)
	r.reject = "peer edge arm"
	if err := r.runTest(t); err == nil || !slices.Equal(r.events, []string{"hub/dry", "hub/try", "hub/save", "edge/dry"}) {
		t.Fatal("failed to isolate approval", err, r.events)
	}
	r.reject = ""
	r.events = nil
	if err := r.runTest(t); err != nil || !slices.Equal(r.events, []string{"edge/dry", "edge/try", "edge/save"}) {
		t.Fatal("replayed completed node", err, r.events)
	}
	r.events = nil
	if err := r.runTest(t); err != nil || len(r.events) != 0 {
		t.Fatal("non-idempotent restart", err, r.events)
	}
}

func TestAdmissionFromInitialMachineConfig(t *testing.T) {
	for _, tc := range []string{"apply", "prepared", "prior-trial", "rollback", "extra-update", "unsaved"} {
		t.Run(tc, func(t *testing.T) {
			r := setup(t)
			delete(r.prior.Machines, "edge")
			before, after := sum(t, content("hub", "before")), sum(t, content("hub", "after"))
			active, version := before, "1"
			if tc == "prepared" {
				active = after
			} else if tc == "prior-trial" {
				active, version = after, "2"
			}
			r.nodes["hub"] = snapshot{boot: bootID, active: active, activeOnlyVersion: version}
			var calls []mode
			r.apply = func(ctx context.Context, host string, payload []byte, step mode) error {
				calls = append(calls, step)
				if host != "hub" || sum(t, payload) != after {
					t.Fatal("wrong target or payload")
				}
				switch step {
				case trial:
					n := snapshot{boot: bootID, active: after, activeOnlyVersion: "2"}
					if tc == "rollback" {
						n.active, n.activeOnlyVersion = before, "3"
					} else if tc == "extra-update" {
						n.activeOnlyVersion = "3"
					}
					r.nodes[host] = n
				case persist:
					if tc != "unsaved" {
						r.nodes[host] = snapshot{boot: bootID, active: after, persistent: after}
					}
				}
				return ctx.Err()
			}
			err := r.runTest(t)
			switch tc {
			case "prior-trial":
				if !errors.Is(err, errActiveOnly) || len(calls) != 0 {
					t.Fatal("accepted a previous trial", calls, err)
				}
			case "rollback", "extra-update":
				if !errors.Is(err, errTrial) || !slices.Equal(calls, []mode{preview, trial}) {
					t.Fatal("persisted an unexpected trial", calls, err)
				}
			case "unsaved":
				if !errors.Is(err, errUnconfirmed) || !slices.Equal(calls, []mode{preview, trial, persist}) {
					t.Fatal("accepted an unconfirmed save", calls, err)
				}
			default:
				if err != nil || tc == "prepared" && len(calls) != 0 || tc == "apply" && !slices.Equal(calls, []mode{preview, trial, persist}) {
					t.Fatal(calls, err)
				}
				calls = nil
				if err = r.runTest(t); err != nil || len(calls) != 0 {
					t.Fatal("repeated a completed change", calls, err)
				}
			}
		})
	}
}

func TestStopBeforeChangingAnyMember(t *testing.T) {
	for _, tc := range []string{"cancel", "unpublished", "foreign", "staged", "preflight", "health", "bad-payload", "boot-change", "approval-expired"} {
		t.Run(tc, func(t *testing.T) {
			r := setup(t)
			switch tc {
			case "cancel":
				r.reject = "review peers arm"
			case "unpublished":
				r.gitErr = errConflict
			case "foreign", "staged":
				n := r.nodes["edge"]
				n.active[0] ^= 1
				if tc == "foreign" {
					n.persistent = n.active
				}
				r.nodes["edge"] = n
			case "preflight":
				old := r.inspect
				r.inspect = func(ctx context.Context, h string) (snapshot, []byte, error) {
					if h == "edge" {
						return snapshot{}, nil, errObservation
					}
					return old(ctx, h)
				}
			case "health":
				r.healthErr = errIdentity
			case "bad-payload":
				old := r.Plan
				r.Plan = func(ctx context.Context, h string, raw []byte) (talosconfig.PeerChange, error) {
					p, e := old(ctx, h, raw)
					p.Payload = content("wrong", "after")
					return p, e
				}
			case "boot-change", "approval-expired":
				old := r.Confirm
				r.Confirm = func(ctx context.Context, d, p string) error {
					if p == "peer hub arm" {
						if tc == "boot-change" {
							n := r.nodes["hub"]
							n.boot = "2b6847c2-1108-4efb-82b8-c35fc0d368ae"
							r.nodes["hub"] = n
						} else {
							r.gitErr = errConflict
						}
					}
					return old(ctx, d, p)
				}
			}
			if err := r.runTest(t); err == nil || len(r.events) > 1 || len(r.events) == 1 && r.events[0] != "hub/dry" {
				t.Fatal("mutation after failed check", err, r.events)
			}
		})
	}
}

func TestUncertainTrialOrPersistenceIsNeverReplayed(t *testing.T) {
	for _, tc := range []string{"try-ack", "health", "git", "save-ack", "readback"} {
		t.Run(tc, func(t *testing.T) {
			r := setup(t)
			apply := r.apply
			r.apply = func(ctx context.Context, h string, b []byte, m mode) error {
				if err := apply(ctx, h, b, m); err != nil {
					return err
				}
				switch {
				case m == trial && tc == "try-ack", m == persist && tc == "save-ack":
					return errUnconfirmed
				case m == trial && tc == "health":
					r.healthErr = errIdentity
				case m == trial && tc == "git":
					r.gitErr = errConflict
				case m == persist && tc == "readback":
					n := r.nodes[h]
					n.persistent[0] ^= 1
					r.nodes[h] = n
				}
				return nil
			}
			e := r.runTest(t)
			if e == nil || len(r.events) < 2 || len(r.events) > 3 {
				t.Fatal("unsafe continuation", e, r.events)
			}
			if tc != "save-ack" && tc != "readback" && (!errors.Is(e, errTrial) || len(r.events) != 2) {
				t.Fatal("saved failed trial", e, r.events)
			}
			r.apply, r.events, r.gitErr, r.healthErr = apply, nil, nil, nil
			e = r.runTest(t)
			if tc == "save-ack" {
				if e != nil || !slices.Equal(r.events, []string{"edge/dry", "edge/try", "edge/save"}) {
					t.Fatal(e, r.events)
				}
			} else if !errors.Is(e, errConflict) || len(r.events) > 0 {
				t.Fatal("overwrote a staged or trial configuration", e, r.events)
			}
		})
	}
}
