package peering

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
)

func resource(t *testing.T, ip, ns, kind, id string, spec any) string {
	t.Helper()
	v, err := json.Marshal(map[string]any{"node": ip, "metadata": map[string]string{"id": id, "type": kind, "namespace": ns, "phase": "running"}, "spec": spec})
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
			cl := client{prior: r.prior, run: func(ctx context.Context, b []byte, args ...string) ([]byte, []byte, error) {
				if b != nil || len(args) != 14 || args[8] != "get" || !slices.Equal(args[:8], []string{"--talosconfig", "/proc/self/fd/3", "--context", "example", "--endpoints", hub, "--nodes", ip}) || args[10] != "--namespace" || args[12] != "--output" || args[13] != "json" {
					t.Fatal("unverified client arguments", args)
				}
				kind := args[9]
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
						return []byte("SECRET"), []byte("SECRET"), errors.New("SECRET")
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
				return []byte(data), nil, ctx.Err()
			}}
			got, err := cl.inspect(t.Context(), host)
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
		cl := client{prior: r.prior, run: func(_ context.Context, _ []byte, args ...string) ([]byte, []byte, error) {
			if args[5] != "10.68.0.1" || args[7] != ip || args[8] != "apply-config" {
				t.Fatal("wrong endpoint or node")
			}
			return nil, []byte("Applied configuration without a reboot\n"), nil
		}}
		if err := cl.apply(t.Context(), name, []byte("fixture"), persist); err != nil {
			t.Fatal("operator apply", err)
		}
	}
	delete(r.prior.Tunnel.Peers, "hub")
	if ip, args, err := (client{prior: r.prior}).target("edge"); ip != "" || args != nil || !errors.Is(err, errRequest) {
		t.Fatal("missing private hub assignment")
	}
}

func TestApplyModeAndAcknowledgment(t *testing.T) {
	const saved = "Applied configuration without a reboot\n"
	const tried = saved + "The config is applied in 'try' mode and will be automatically reverted back in 5m0s\n"
	const dry = "Dry run summary:\nApplied configuration without a reboot (skipped in dry-run).\nConfig diff:\n\n"
	r := setup(t)
	body := []byte("synthetic-secret")
	for index, row := range []struct {
		step         mode
		flags, reply string
		ok           bool
	}{
		{preview, "--mode try --timeout 5m0s --dry-run", dry + "- a\n+ b\n", true},
		{preview, "--mode try --timeout 5m0s --dry-run", dry + "No changes.\n", false},
		{trial, "--mode try --timeout 5m0s", tried, true},
		{trial, "--mode try --timeout 5m0s", saved, false},
		{trial, "--mode try --timeout 5m0s", "warning synthetic-secret", false},
		{persist, "--mode no-reboot", saved, true},
		{persist, "--mode no-reboot", "", false},
		{persist, "--mode no-reboot", tried, false},
	} {
		t.Run(fmt.Sprint(index), func(t *testing.T) {
			calls := 0
			cl := client{prior: r.prior, run: func(ctx context.Context, b []byte, args ...string) ([]byte, []byte, error) {
				calls++
				if !bytes.Equal(b, body) || strings.Contains(strings.Join(args, " "), string(body)) || strings.Join(args[8:], " ") != "apply-config --file /dev/stdin "+row.flags || args[5] != "192.0.2.10" || args[7] != "10.68.0.2" {
					t.Fatal("unsafe or unexpected mutation")
				}
				return nil, []byte(row.reply), nil
			}}
			e := cl.apply(t.Context(), "edge", body, row.step)
			if (e == nil) != row.ok || calls != 1 || e != nil && strings.Contains(e.Error(), string(body)) {
				t.Fatal("unconfirmed or repeated apply", e)
			}
		})
	}
}
