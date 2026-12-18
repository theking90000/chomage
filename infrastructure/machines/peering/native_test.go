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
	for _, test := range []string{"hub", "edge", "missing-persistent", "foreign", "boot-change", "unknown-node", "sensitive-error", "truncated", "wrong-source"} {
		t.Run(test, func(t *testing.T) {
			r := setup(t)
			host, ip := "hub", "192.0.2.10"
			if test == "edge" {
				host, ip = "edge", "10.68.0.2"
			}
			if test == "unknown-node" {
				host = "unassigned"
			}
			boots, reads := 0, 0
			cl := client{prior: r.prior, run: func(ctx context.Context, b []byte, args ...string) ([]byte, []byte, error) {
				if b != nil || len(args) != 14 || args[8] != "get" || !slices.Equal(args[:8], []string{"--talosconfig", "/proc/self/fd/3", "--context", "example", "--endpoints", "192.0.2.10", "--nodes", ip}) || args[10] != "--namespace" || args[12] != "--output" || args[13] != "json" {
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
			if test == "hub" || test == "edge" {
				if err != nil || got.boot != bootID || got.active != sum(t, content(host, "after")) || got.persistent != sum(t, content(host, "before")) || boots != 2 || reads != 1 {
					t.Fatal("could not authenticate both views", err)
				}
			} else if err == nil || strings.Contains(err.Error(), "SECRET") || got != (snapshot{}) || test == "foreign" && reads > 0 {
				t.Fatal("unexpected read or response")
			}
		})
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
