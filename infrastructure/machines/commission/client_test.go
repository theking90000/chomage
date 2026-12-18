package commission

import (
	"bytes"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func syntheticClients(t *testing.T) (intent.Config, string) {
	t.Helper()
	return syntheticClientsAt(t, ip)
}

func syntheticClientsAt(t *testing.T, endpoint string) (intent.Config, string) {
	t.Helper()
	if _, err := exec.LookPath("talosctl"); err != nil {
		t.Skip("requires local talosctl v1.14.8 for offline synthetic credentials")
	}
	c := inventory(t)
	secrets, err := talosconfig.NewSecrets(t.Context(), c.Cluster.Talos)
	must(t, err)
	defer clear(secrets)
	trust, tc, kc, err := talosconfig.InitialClients(t.Context(), talosconfig.Request{
		Name: c.Cluster.Name, Role: "controlplane", Endpoint: netip.MustParseAddr(endpoint), TalosVersion: c.Cluster.Talos, KubernetesVersion: kubernetes, Secrets: secrets,
	})
	must(t, err)
	defer clear(tc)
	defer clear(kc)
	c.Cluster.Trust = trust
	c.Cluster.Trust.Pending = intent.Installing
	dir := t.TempDir()
	must(t, os.Chmod(dir, 0700))
	must(t, os.WriteFile(filepath.Join(dir, "talosconfig"), tc, 0600))
	must(t, os.WriteFile(filepath.Join(dir, "kubeconfig"), kc, 0600))
	return c, dir
}

func TestOfflineSealedProfiles(t *testing.T) {
	c, dir := syntheticClients(t)
	tc, err := exec.LookPath("talosctl")
	must(t, err)
	kc, err := exec.LookPath("kubectl-1.37")
	if err != nil {
		t.Skip("requires kubectl-1.37 for offline config parsing")
	}
	ctx := t.Context()
	s, err := open(ctx, c, dir, intent.Installing)
	must(t, err)
	defer s.close()
	for _, test := range []struct {
		name, bin string
		args      []string
		want      string
	}{
		{"talosconfig", tc, []string{"--talosconfig", "/proc/self/fd/3", "--context", "synthetic", "config", "info"}, "synthetic"},
		{"kubeconfig", kc, []string{"--kubeconfig", "/proc/self/fd/3", "config", "current-context"}, "admin@synthetic"},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(dir, test.name)
			raw, err := os.ReadFile(path)
			must(t, err)
			defer clear(raw)
			f, err := sealed(raw)
			must(t, err)
			defer f.Close()
			if _, err := f.Write([]byte("X")); err == nil {
				t.Fatal("unsealed client")
			}
			must(t, os.WriteFile(path, []byte("REPLACED"), 0600))
			for range 2 {
				// These subcommands only parse local config. No network or cluster.
				out, err := run(ctx, test.bin, f, test.args...)
				must(t, err)
				if !bytes.Contains(out, []byte(test.want)) {
					t.Fatal("wrong context")
				}
			}
		})
	}
	if _, err := open(ctx, c, dir, intent.Installing); !errors.Is(err, ErrProfile) {
		t.Fatal("changed credentials accepted")
	}
}

func TestPrivateInputBoundaries(t *testing.T) {
	for _, test := range []string{"missing", "symlink", "hardlink", "directory", "perms", "public", "parent", "empty", "large", "relative", "not-clean"} {
		t.Run(test, func(t *testing.T) {
			dir := t.TempDir()
			must(t, os.Chmod(dir, 0700))
			path := filepath.Join(dir, "kubeconfig")
			other := filepath.Join(dir, "talosconfig")
			must(t, os.WriteFile(other, []byte("synthetic"), 0400))
			switch test {
			case "missing":
			case "symlink":
				must(t, os.Symlink(other, path))
			case "hardlink":
				must(t, os.Link(other, path))
			case "directory":
				must(t, os.Mkdir(path, 0700))
			default:
				must(t, os.WriteFile(path, []byte("synthetic"), 0600))
				switch test {
				case "perms":
					must(t, os.Chmod(path, 0644))
				case "public":
					must(t, os.Chmod(dir, 0755))
				case "parent":
					alias := filepath.Join(t.TempDir(), "alias")
					must(t, os.Symlink(dir, alias))
					dir = alias
				case "empty":
					must(t, os.Truncate(path, 0))
				case "large":
					must(t, os.Truncate(path, intent.MaxDocument+1))
				case "relative":
					dir = "."
				case "not-clean":
					dir += "/."
				}
			}
			if tc, kc, err := private(dir); !errors.Is(err, ErrProfile) || tc != nil || kc != nil {
				t.Fatal("unsafe profile accepted")
			}
		})
	}
}

// Only synthetic scripts are on PATH for the public entry point drill.
// Scripts verify explicit selectors and sealed files without reading keys.
func fakeTools(t *testing.T, bin string, f *transcript) {
	t.Helper()
	fakeToolsAt(t, bin, f, ip)
}

func fakeToolsAt(t *testing.T, bin string, f *transcript, endpoint string) {
	t.Helper()
	for _, tool := range []string{"talosctl", "kubectl-1.37"} {
		var body strings.Builder
		body.WriteString("#!/bin/sh\nset -eu\n[ \"$HOME\" = /nonexistent ] && [ \"$KUBECONFIG\" = /dev/null ] && [ \"$TALOSCONFIG\" = /dev/null ] || exit 91\n")
		reports := f.talos
		if tool == "talosctl" {
			fmt.Fprintf(&body, `if [ "$*" = "version --client --short" ]; then printf 'Client:\nTalos v1.14.8\n'; exit; fi
[ "$1 $2 $3 $4 $5 $6 $7 $8" = "--talosconfig /proc/self/fd/3 --context synthetic --endpoints %s --nodes %s" ] || exit 90
shift 8
`, endpoint, endpoint)
		} else {
			body.WriteString(`if [ "$*" = "version --client --output=json" ]; then printf '%s' '{"clientVersion":{"gitVersion":"v1.37.1"}}'; exit; fi
[ "$1 $2 $3 $4 $5 $6 $7" = "--kubeconfig /proc/self/fd/3 --context admin@synthetic --request-timeout=10s get --raw" ] || exit 90
shift 7
`)
			reports = f.kube
		}
		body.WriteString("[ -s /proc/self/fd/3 ] || exit 92\ncase \"$*\" in\n")
		for key, val := range reports {
			args := key
			if strings.HasSuffix(key, ".talos.dev") {
				args = "get " + key + " --namespace " + namespace(key) + " --output json"
			}
			fmt.Fprintf(&body, "'%s') ", args)
			if key == "bootstrap" {
				fmt.Fprintf(&body, "printf x >> '%s'; ", filepath.Join(bin, "dispatch"))
			}
			if strings.ContainsAny(val, "'") {
				t.Fatal("invalid fixture text")
			}
			fmt.Fprintf(&body, "printf '%%s' '%s';;\n", val)
		}
		body.WriteString("*) echo UNEXPECTED >&2; exit 93;;\nesac\n")
		must(t, os.WriteFile(filepath.Join(bin, tool), []byte(body.String()), 0700))
	}
}

func TestPublicCommissioningUsesPrivateOperatorEndpoint(t *testing.T) {
	c, dir := syntheticClientsAt(t, nodeIP)
	c = withTunnel(t, c)
	s, first := operatorFixture(t, false)
	c.Tunnel.Operator = s.m.tunnel.Operator
	bin := t.TempDir()
	fakeToolsAt(t, bin, first, nodeIP)
	t.Setenv("PATH", bin)
	ctx := t.Context()
	p, err := Check(ctx, c, dir)
	must(t, err)
	c.Cluster.Trust.Pending = intent.StartingEtcd
	must(t, Bootstrap(ctx, c, dir, p, currentReservation))
	_, ready := operatorFixture(t, true)
	fakeToolsAt(t, bin, ready, nodeIP)
	if uid, err := Ready(ctx, c, dir); uid != namespaceID || err != nil {
		t.Fatal("private commissioning", err)
	}
	for _, file := range []string{"talosconfig", "kubeconfig"} {
		path := filepath.Join(dir, file)
		raw, err := os.ReadFile(path)
		must(t, err)
		defer clear(raw)
		changed := bytes.ReplaceAll(raw, []byte(nodeIP), []byte(ip))
		defer clear(changed)
		must(t, os.WriteFile(path, changed, 0600))
		if uid, err := Ready(ctx, c, dir); uid != "" || !errors.Is(err, ErrProfile) {
			t.Fatal("management endpoint accepted", file, err)
		}
		must(t, os.WriteFile(path, raw, 0600))
	}
}

func TestPublicOfflineCommissioning(t *testing.T) {
	c, dir := syntheticClients(t)
	bin := t.TempDir()
	_, first := fixture(t, false)
	fakeTools(t, bin, first)
	t.Setenv("PATH", bin)
	t.Setenv("TALOSCONFIG", "SECRET")
	t.Setenv("KUBECONFIG", "SECRET")
	ctx := t.Context()
	p, err := Check(ctx, c, dir)
	must(t, err)
	c.Cluster.Trust.Pending = intent.StartingEtcd
	must(t, p.Recheck(ctx, c, dir))
	marker := filepath.Join(bin, "dispatch")
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("read-only preflight wrote to node")
	}
	changed := c
	changed.Cluster.Trust.KubernetesCA = "sha256:" + strings.Repeat("c", 64)
	if err := Bootstrap(ctx, changed, dir, p, currentReservation); !errors.Is(err, ErrProfile) {
		t.Fatal("wrong kube CA accepted", err)
	}
	changed = c
	changed.Cluster.Trust.TalosCA = "sha256:" + strings.Repeat("d", 64)
	if err := Bootstrap(ctx, changed, dir, p, currentReservation); !errors.Is(err, ErrProfile) {
		t.Fatal("wrong Talos CA accepted", err)
	}
	must(t, Bootstrap(ctx, c, dir, p, currentReservation))
	if !errors.Is(Bootstrap(ctx, c, dir, p, currentReservation), ErrProof) {
		t.Fatal("replay accepted")
	}
	_, second := fixture(t, true)
	fakeTools(t, bin, second)
	uid, err := Ready(ctx, c, dir)
	must(t, err)
	if uid != namespaceID {
		t.Fatal("wrong namespace")
	}
	data, err := os.ReadFile(marker)
	must(t, err)
	if string(data) != "x" {
		t.Fatal("wrong number of simulated dispatches")
	}
}

func TestCommandBounds(t *testing.T) {
	for _, code := range []string{"echo SECRET >&2", "echo SECRET; exit 1"} {
		out, err := run(t.Context(), "/bin/sh", nil, "-c", code)
		if !errors.Is(err, ErrPending) || out != nil || strings.Contains(err.Error(), "SECRET") {
			t.Fatal("command result leaked", err)
		}
	}
}
