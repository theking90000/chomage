package peering

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"

	machine "github.com/siderolabs/talos/pkg/machinery/api/machine"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
)

func TestNoRebootConditionalUpdates(t *testing.T) {
	for _, test := range []string{"apply", "plan", "initial-apply", "initial-plan", "unconfirmed", "staged", "boot", "stale", "source", "lost-reply", "missing-persistent", "kernel-only"} {
		t.Run(test, func(t *testing.T) {
			r := setup(t)
			hosts := map[string]observe.HostNetwork{}
			configs := map[string]string{}
			for name := range r.prior.Machines {
				hosts[name] = observe.HostNetwork{Boot: bootID, Evidence: &reconcile.TunnelEvidence{}}
				configs[name] = "before"
			}
			ipName := map[string]string{"10.68.0.1": "hub", "10.68.0.2": "edge"}
			var events []string
			boot := bootID
			var readsAfterWrite atomic.Int32
			cl := client{prior: r.prior}
			cl.list = func(ctx context.Context, ip, ns, kind string) ([]byte, error) {
				name := ipName[ip]
				if name == "" {
					t.Fatal("unapproved target")
				}
				switch kind {
				case bootKind:
					return []byte(resource(t, ip, ns, kind, "boot-id", map[string]string{"bootID": boot})), nil
				case hardwareKind:
					return []byte(resource(t, ip, ns, kind, "systeminformation", map[string]string{"uuid": bootID})), nil
				case configKind:
					active := string(content(name, configs[name]))
					if configs[name] == "after" {
						readsAfterWrite.Add(1)
					}
					saved := active
					if name == "hub" && test == "staged" {
						saved = string(content(name, "other"))
					}
					if (test == "initial-plan" || test == "initial-apply" || test == "unconfirmed") && configs[name] == "before" {
						return []byte(versionedResource(t, ip, ns, kind, "v1alpha1", "1", active)), nil
					}
					if test == "unconfirmed" {
						return []byte(versionedResource(t, ip, ns, kind, "v1alpha1", "2", active)), nil
					}
					data := resource(t, ip, ns, kind, "v1alpha1", active)
					if test != "missing-persistent" {
						data += resource(t, ip, ns, kind, "persistent", saved)
					}
					return []byte(data), nil
				}
				t.Fatal("unexpected read")
				return nil, nil
			}
			cl.applyConfig = func(ctx context.Context, ip string, req *machine.ApplyConfigurationRequest) (*machine.ApplyConfigurationResponse, error) {
				name := ipName[ip]
				if req.Mode != machine.ApplyConfigurationRequest_NO_REBOOT || !bytes.Equal(req.Data, content(name, "after")) {
					t.Fatal("unexpected mode or data")
				}
				if req.DryRun {
					events = append(events, name+"/preview")
					if test == "boot" {
						boot = "2b6847c2-1108-4efb-82b8-c35fc0d368ae"
					}
					if test == "stale" {
						configs[name] = "other"
					}
				} else {
					events = append(events, name+"/write")
					configs[name] = "after"
					if test == "lost-reply" {
						return nil, context.DeadlineExceeded
					}
				}
				return &machine.ApplyConfigurationResponse{Messages: []*machine.ApplyConfiguration{{Mode: req.Mode}}}, nil
			}
			edit := func(name string, raw []byte, host observe.HostNetwork) ([]byte, error) {
				if bytes.Equal(raw, content(name, "after")) || test == "kernel-only" {
					return nil, nil
				}
				return content(name, "after"), nil
			}
			authorize := func(ctx context.Context, _ string) error {
				if test == "source" {
					return errors.New("unpublished")
				}
				return ctx.Err()
			}
			if test == "plan" || test == "initial-plan" {
				authorize = nil
			}
			if test == "kernel-only" {
				hosts["edge"].Evidence.AdditionalDrift = true
			}
			changes, err := cl.networks(t.Context(), hosts, edit, authorize)
			switch test {
			case "apply", "initial-apply", "lost-reply":
				if test != "lost-reply" && (err != nil || !slices.Equal(events, []string{"edge/preview", "edge/write", "hub/preview", "hub/write"})) {
					t.Fatal(events, err)
				}
				if test == "lost-reply" && (!errors.Is(err, errUnconfirmed) || len(events) != 2 || readsAfterWrite.Load() != 1) {
					t.Fatal(events, err)
				}
				events = nil
				_, err = cl.networks(t.Context(), hosts, edit, authorize)
				if test == "lost-reply" {
					if !slices.Equal(events, []string{"hub/preview", "hub/write"}) {
						t.Fatal("replayed write on restart", events)
					}
					events = nil
					_, err = cl.networks(t.Context(), hosts, edit, authorize)
				}
				if err != nil || len(events) != 0 {
					t.Fatal("non-empty second pass", events, err)
				}
			case "unconfirmed":
				if !errors.Is(err, errUnconfirmed) || !slices.Equal(events, []string{"edge/preview", "edge/write"}) {
					t.Fatal("accepted active configuration as persistence", events, err)
				}
			case "plan", "initial-plan":
				if err != nil || len(events) != 0 || len(changes) != 2 {
					t.Fatal("plan dispatched a request or suppressed drift", events, err)
				}
			case "source", "boot", "stale":
				if err == nil || !slices.Equal(events, []string{"edge/preview"}) {
					t.Fatal("unsafe apply", events, err)
				}
			default:
				if err == nil || len(events) > 0 {
					t.Fatal("failed preflight", events, err)
				}
			}
		})
	}
}

func TestControlPlaneRequestsOnlyChangeSelectedMachine(t *testing.T) {
	c := instance.Config{Machines: map[string]coreapi.Machine{
		"a":      {Role: "controlplane", Address: "192.0.2.10"},
		"b":      {Role: "controlplane", Address: "192.0.2.11", Identity: coreapi.Identity{UUID: bootID}, Hostname: "cp-two"},
		"c":      {Role: "controlplane", Address: "192.0.2.12"},
		"worker": {Role: "worker"},
	}, Tunnel: &networkplan.ResolvedNetwork{Hub: "a", Peers: map[string]networkplan.WireGuardPeer{
		"a": {Address: "10.68.0.1"}, "b": {Address: "10.68.0.2"}, "c": {Address: "10.68.0.3"},
	}}}
	raw := `version: v1alpha1
machine: {type: controlplane}
cluster: {name: example}
---
apiVersion: v1alpha1
kind: HostnameConfig
hostname: cp-two
---
apiVersion: v1alpha1
kind: KubeAPIServerConfig
---
apiVersion: v1alpha1
kind: KubeControllerManagerConfig
---
apiVersion: v1alpha1
kind: KubeSchedulerConfig
`
	cl := client{prior: c}
	cl.list = func(_ context.Context, ip, ns, kind string) ([]byte, error) {
		if ip != "10.68.0.2" {
			t.Fatal("read unrelated machine", ip)
		}
		switch kind {
		case bootKind:
			return []byte(resource(t, ip, ns, kind, "boot-id", map[string]string{"bootID": bootID})), nil
		case hardwareKind:
			return []byte(resource(t, ip, ns, kind, "systeminformation", map[string]string{"uuid": bootID})), nil
		case configKind:
			return []byte(resource(t, ip, ns, kind, "v1alpha1", raw) + resource(t, ip, ns, kind, "persistent", raw)), nil
		}
		t.Fatal("unexpected read")
		return nil, nil
	}
	var writes, previews, checks int
	cl.applyConfig = func(_ context.Context, ip string, req *machine.ApplyConfigurationRequest) (*machine.ApplyConfigurationResponse, error) {
		if ip != "10.68.0.2" || req.Mode != machine.ApplyConfigurationRequest_NO_REBOOT || !bytes.Contains(req.Data, []byte("384Mi")) {
			t.Fatal("incorrect repair target or payload")
		}
		if req.DryRun {
			previews++
		} else {
			writes++
			raw = string(req.Data)
		}
		return &machine.ApplyConfigurationResponse{Messages: []*machine.ApplyConfiguration{{Mode: req.Mode}}}, nil
	}
	verify := func(context.Context) error { checks++; return nil }
	if err := cl.controlPlaneRequests(t.Context(), "worker", verify); !errors.Is(err, errRequest) {
		t.Fatal("accepted a worker")
	}
	for range 2 {
		if err := cl.controlPlaneRequests(t.Context(), "b", verify); err != nil || previews != 1 || writes != 1 || checks != 1 {
			t.Fatal("expected exactly one guarded write across two passes", previews, writes, checks, err)
		}
	}
}
