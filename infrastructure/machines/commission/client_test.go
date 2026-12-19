package commission

import (
	"bytes"
	"errors"
	"net/netip"
	"os"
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

func TestNativeProfiles(t *testing.T) {
	c, dir := syntheticClients(t)
	t.Setenv("PATH", t.TempDir())
	s, err := open(t.Context(), c, dir, intent.Installing)
	must(t, err)
	defer s.close()
	for _, file := range []string{"talosconfig", "kubeconfig"} {
		path := filepath.Join(dir, file)
		raw, err := os.ReadFile(path)
		must(t, err)
		must(t, os.WriteFile(path, []byte("REPLACED"), 0600))
		if _, err = open(t.Context(), c, dir, intent.Installing); !errors.Is(err, ErrProfile) {
			t.Fatal("changed credentials accepted")
		}
		must(t, os.WriteFile(path, raw, 0600))
		clear(raw)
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
func TestPublicCommissioningUsesPrivateOperatorEndpoint(t *testing.T) {
	c, dir := syntheticClientsAt(t, nodeIP)
	c = withTunnel(t, c)
	s, _ := operatorFixture(t, false)
	c.Tunnel.Operator = s.m.tunnel.Operator
	ctx := t.Context()
	t.Setenv("PATH", t.TempDir())
	native, err := open(ctx, c, dir, intent.Installing)
	must(t, err)
	defer native.close()
	if native.m.clientIP != nodeIP {
		t.Fatal("wrong native endpoint")
	}
	c.Cluster.Trust.Pending = intent.StartingEtcd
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

func TestNativeProfileProofBinding(t *testing.T) {
	c, dir := syntheticClients(t)
	ctx := t.Context()
	first, err := open(ctx, c, dir, intent.Installing)
	must(t, err)
	defer first.close()
	mock, _ := fixture(t, false)
	mock.binding = first.binding
	p, err := mock.check()
	must(t, err)
	c.Cluster.Trust.Pending = intent.StartingEtcd
	for _, ca := range []string{"talos", "kubernetes"} {
		changed := c
		if ca == "talos" {
			changed.Cluster.Trust.TalosCA = "sha256:" + strings.Repeat("c", 64)
		} else {
			changed.Cluster.Trust.KubernetesCA = "sha256:" + strings.Repeat("d", 64)
		}
		if err := Bootstrap(ctx, changed, dir, p, currentReservation); !errors.Is(err, ErrProfile) {
			t.Fatal("wrong CA accepted", err)
		}
	}
	second, err := open(ctx, c, dir, intent.StartingEtcd)
	must(t, err)
	defer second.close()
	if first.binding != second.binding {
		t.Fatal("proof was not bound to the same clients")
	}
}
