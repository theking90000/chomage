package networking

import (
	"bytes"
	"context"
	"net/netip"
	"os/exec"
	"testing"
	"time"
)

// Exercise the actual parser and machine validator with synthetic, single-use
// material. Never send secrets via arguments, ambient configuration or logs.
func TestTalosMetal(t *testing.T) {
	if testing.Short() {
		t.Skip("requires local talosctl v1.14.8")
	}
	bin, err := exec.LookPath("talosctl")
	if err != nil {
		t.Skip("requires local talosctl v1.14.8")
	}
	dir := t.TempDir()
	run := func(input []byte, args ...string) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Dir = dir
		cmd.Env = []string{"HOME=" + dir, "XDG_CONFIG_HOME=" + dir, "PATH=/usr/bin:/bin", "LC_ALL=C"}
		cmd.Stdin = bytes.NewReader(input)
		out, err := cmd.Output()
		if err != nil {
			var labels []string
			if e, ok := err.(*exec.ExitError); ok {
				for _, label := range []string{"unknown", "WireguardConfig", "NetworkRuleConfig", "LinkConfig", "DHCPv4Config", "ResolverConfig", "duplicate", "route", "mtu", "ingress", "invalid", "patch", "unmarshal", "decode", "peers", "ports", "subnet", "key", "stdin", "yaml", "document", "endpoint"} {
					if bytes.Contains(e.Stderr, []byte(label)) {
						labels = append(labels, label)
					}
				}
			}
			t.Fatalf("talosctl %s failed (diagnostic categories %v)", args[0], labels)
		}
		return out
	}
	if !bytes.Contains(run(nil, "version", "--client"), []byte("v1.14.8\n")) {
		t.Skip("requires talosctl v1.14.8")
	}
	m, keys := example(t)
	validate := func(name string) {
		t.Helper()
		patch, err := m.Render(name, keys[name])
		if err != nil {
			t.Fatal(err)
		}
		role := "worker"
		if m.Nodes[name].ControlPlane {
			role = "controlplane"
		}
		machine := run(patch, "gen", "config", "synthetic", "https://10.68.0.1:6443", "--talos-version", "v1.14.8", "--output-types", role, "--output", "-", "--with-docs=false", "--with-examples=false", "--config-patch", "@/dev/stdin")
		clear(patch)
		for _, kind := range []string{"ResolverConfig", "WireguardConfig", "NetworkDefaultActionConfig"} {
			if bytes.Count(machine, []byte("kind: "+kind+"\n")) != 1 {
				t.Fatalf("expected exactly one %s", kind)
			}
		}
		if m.Operator != nil && name == m.Hub {
			docs, rules := inspectDocuments(t, machine, true)
			checkOperatorHub(t, m, docs, rules)
		} else if len(m.Nodes) == 1 {
			docs, rules := inspectDocuments(t, machine, true)
			checkLoneHub(t, m, keys[name], docs, rules)
		}
		run(machine, "validate", "--config", "/dev/stdin", "--mode", "metal", "--strict")
		clear(machine)
	}
	for _, name := range []string{"hub", "nat", "metal"} {
		validate(name)
	}

	// Exercise bracketed IPv6 transport endpoints, static IPv6 alongside
	// DHCPv4, and the multi-control-plane etcd rule in the actual parser.
	m.Endpoint = netip.MustParseAddrPort("[2001:db8:18::10]:51820")
	gateway := m.Members["10.68.0.1"]
	gateway.Endpoint = m.Endpoint.String()
	m.Members[gateway.Address] = gateway
	m.TransportCIDRs = []netip.Prefix{prefix("2001:db8:20::2/128"), prefix("2001:db8:30::3/128")}
	for i, name := range []string{"nat", "metal"} {
		n := m.Nodes[name]
		n.ControlPlane = true
		n.IPv6 = m.TransportCIDRs[i]
		n.Gateway6 = addr("fe80::1")
		m.Nodes[name] = n
	}
	validate("nat")

	// A preconfigured hub must be valid without any peer or transport rule.
	m, keys = hubOnly(t)
	validate(m.Hub)
	m.AdminAPI = true
	validate(m.Hub)

	// Verify Talos preserves a single public WireGuard port and the
	// isolated API sources during a real strategic merge.
	m, keys = operatorMesh(t)
	validate(m.Hub)
	validate("nat")
	m.Nodes = map[string]Node{m.Hub: m.Nodes[m.Hub]}
	validate(m.Hub)
}
