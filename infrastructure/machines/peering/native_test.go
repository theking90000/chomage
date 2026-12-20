package peering

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	machine "github.com/siderolabs/talos/pkg/machinery/api/machine"

	"github.com/theking90000/chomage/configuration/intent"
)

func resource(t *testing.T, ip, ns, kind, id string, spec any) string {
	t.Helper()
	return versionedResource(t, ip, ns, kind, id, "", spec)
}

func versionedResource(t *testing.T, ip, ns, kind, id, version string, spec any) string {
	t.Helper()
	v, err := json.Marshal(map[string]any{"node": ip, "metadata": map[string]string{"id": id, "type": kind, "namespace": ns, "phase": "running", "version": version}, "spec": spec})
	if err != nil {
		t.Fatal(err)
	}
	return string(v) + "\n"
}

func TestReadBothConfigurationsOnVerifiedBoot(t *testing.T) {
	for _, test := range []string{"hub", "edge", "operator-hub", "operator-edge", "operator-wrong-source", "missing-persistent", "foreign", "boot-change", "unknown-node", "sensitive-error", "truncated", "wrong-source"} {
		t.Run(test, func(t *testing.T) {
			r := setup(t)
			hub := "192.0.2.10"
			if strings.HasPrefix(test, "operator-") {
				r.prior.Tunnel.Operator = &intent.TunnelPeer{Address: "10.68.0.254"}
				hub = "10.68.0.1"
			}
			host, ip := "hub", hub
			if test == "edge" || test == "operator-edge" {
				host, ip = "edge", "10.68.0.2"
			}
			if test == "unknown-node" {
				host = "unassigned"
			}
			boots, reads := 0, 0
			cl := client{prior: r.prior, list: func(ctx context.Context, node, ns, kind string) ([]byte, error) {
				if node != ip || r.prior.ClientAddress(r.prior.Tunnel.Hub) != hub {
					t.Fatal("unverified client endpoint")
				}
				var data string
				switch kind {
				case bootKind:
					boots++
					id := bootID
					if test == "boot-change" && boots == 2 {
						id = "2b6847c2-1108-4efb-82b8-c35fc0d368ae"
					}
					data = resource(t, ip, "runtime", kind, "boot-id", map[string]string{"bootID": id})
				case hardwareKind:
					id := bootID
					if test == "foreign" {
						id = "2b6847c2-1108-4efb-82b8-c35fc0d368ae"
					}
					data = resource(t, ip, "hardware", kind, "systeminformation", map[string]string{"uuid": strings.ToUpper(id)})
				case configKind:
					reads++
					if test == "sensitive-error" {
						return nil, errors.New("SECRET")
					}
					source := ip
					if test == "wrong-source" {
						source = "203.0.113.9"
					} else if test == "operator-wrong-source" {
						source = "192.0.2.10"
					}
					data = resource(t, source, "config", kind, "v1alpha1", string(content(host, "after")))
					if test != "missing-persistent" {
						data += resource(t, source, "config", kind, "persistent", string(content(host, "before")))
					}
					if test == "truncated" {
						data = data[:len(data)-12]
					}
				default:
					t.Fatal("unexpected resource", kind)
				}
				return []byte(data), ctx.Err()
			}}
			got, raw, err := cl.inspect(t.Context(), host)
			defer clear(raw)
			if test == "hub" || test == "edge" || test == "operator-hub" || test == "operator-edge" {
				if err != nil || got.boot != bootID || got.active != sum(t, content(host, "after")) || got.persistent != sum(t, content(host, "before")) || boots != 2 || reads != 1 {
					t.Fatal("could not authenticate both views", err)
				}
			} else if err == nil || strings.Contains(err.Error(), "SECRET") || got != (snapshot{}) || test == "foreign" && reads > 0 {
				t.Fatal("unexpected read or response")
			}
		})
	}
}

func TestOperatorPeeringCannotFallBackToManagement(t *testing.T) {
	r := setup(t)
	r.prior.Tunnel.Operator = &intent.TunnelPeer{Address: "10.68.0.254"}
	for name, ip := range map[string]string{"hub": "10.68.0.1", "edge": "10.68.0.2"} {
		cl := client{prior: r.prior, applyConfig: func(_ context.Context, node string, req *machine.ApplyConfigurationRequest) (*machine.ApplyConfigurationResponse, error) {
			if node != ip || req.Mode != machine.ApplyConfigurationRequest_NO_REBOOT {
				t.Fatal("wrong node or mode")
			}
			return &machine.ApplyConfigurationResponse{Messages: []*machine.ApplyConfiguration{{Mode: req.Mode}}}, nil
		}}
		if err := cl.apply(t.Context(), name, []byte("fixture"), persist); err != nil {
			t.Fatal(err)
		}
	}
	delete(r.prior.Tunnel.Peers, "hub")
	if ip, err := (client{prior: r.prior}).target("edge"); ip != "" || !errors.Is(err, errRequest) {
		t.Fatal("missing private hub assignment")
	}
}
func TestApplyModeAndAcknowledgment(t *testing.T) {
	r := setup(t)
	body := []byte("synthetic-secret")
	for index, row := range []struct {
		step     mode
		response machine.ApplyConfigurationRequest_Mode
		details  string
		ok       bool
	}{
		{preview, machine.ApplyConfigurationRequest_TRY, "Config diff:\n- a\n+ b", true},
		{preview, machine.ApplyConfigurationRequest_TRY, "Config diff:\nNo changes.", false},
		{trial, machine.ApplyConfigurationRequest_TRY, "", true},
		{trial, machine.ApplyConfigurationRequest_NO_REBOOT, "", false},
		{persist, machine.ApplyConfigurationRequest_NO_REBOOT, "", true},
		{persist, machine.ApplyConfigurationRequest_TRY, "", false},
	} {
		t.Run(fmt.Sprint(index), func(t *testing.T) {
			calls := 0
			cl := client{prior: r.prior, applyConfig: func(ctx context.Context, node string, req *machine.ApplyConfigurationRequest) (*machine.ApplyConfigurationResponse, error) {
				calls++
				if node != "10.68.0.2" || !bytes.Equal(body, req.Data) || req.DryRun != (row.step == preview) || row.step != persist && req.TryModeTimeout.AsDuration() != rollback {
					t.Fatal("wrong parameters")
				}
				return &machine.ApplyConfigurationResponse{Messages: []*machine.ApplyConfiguration{{Mode: row.response, ModeDetails: row.details}}}, nil
			}}
			if err := cl.apply(t.Context(), "edge", body, row.step); (err == nil) != row.ok || calls != 1 {
				t.Fatal("unconfirmed or repeated apply", err)
			}
		})
	}
}
