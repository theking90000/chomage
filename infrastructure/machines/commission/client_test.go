package commission

import (
	"bytes"
	"errors"
	"net/netip"
	"strings"
	"testing"

	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func syntheticClients(t *testing.T) (instance.Config, *observe.Profiles) {
	t.Helper()
	return syntheticClientsAt(t, ip)
}

func syntheticClientsAt(t *testing.T, endpoint string) (instance.Config, *observe.Profiles) {
	t.Helper()

	c := inventory(t)
	secrets, err := talosconfig.NewSecrets(t.Context(), c.Cluster.Talos)
	must(t, err)
	defer clear(secrets)
	trust, tc, kc, err := talosconfig.InitialClients(t.Context(), talosconfig.Request{
		Name: c.Cluster.Name, Role: "controlplane", Endpoint: netip.MustParseAddr(endpoint), TalosVersion: c.Cluster.Talos, KubernetesVersion: c.Cluster.Kubernetes, Secrets: secrets,
	})
	must(t, err)
	t.Cleanup(func() { clear(tc); clear(kc) })
	c.Cluster.Trust = trust
	c.Cluster.Trust.Pending = instance.Installing
	return c, &observe.Profiles{Talos: tc, Kubernetes: kc}
}

func TestNativeProfiles(t *testing.T) {
	c, pair := syntheticClients(t)
	t.Setenv("PATH", t.TempDir())
	s, err := open(t.Context(), c, pair, instance.Installing)
	must(t, err)
	defer s.close()
	for _, invalid := range [][]byte{nil, []byte("REPLACED"), make([]byte, resources.MaxDocument+1)} {
		for _, bad := range []*observe.Profiles{{Talos: invalid, Kubernetes: pair.Kubernetes}, {Talos: pair.Talos, Kubernetes: invalid}} {
			if _, err := open(t.Context(), c, bad, instance.Installing); !errors.Is(err, ErrProfile) {
				t.Fatal("invalid credentials accepted")
			}
		}
	}
}

func TestPublicCommissioningUsesPrivateOperatorEndpoint(t *testing.T) {
	c, pair := syntheticClientsAt(t, nodeIP)
	c = withTunnel(t, c)
	ctx := t.Context()
	t.Setenv("PATH", t.TempDir())
	native, err := open(ctx, c, pair, instance.Installing)
	must(t, err)
	defer native.close()
	if native.m.nodeIP != nodeIP {
		t.Fatal("wrong native endpoint")
	}
	c.Cluster.Trust.Pending = instance.StartingEtcd
	for _, raw := range []*[]byte{&pair.Talos, &pair.Kubernetes} {
		original := *raw
		*raw = bytes.ReplaceAll(original, []byte(nodeIP), []byte(ip))
		if uid, err := Ready(ctx, c, pair); uid != "" || !errors.Is(err, ErrProfile) {
			t.Fatal("management endpoint accepted", err)
		}
		clear(*raw)
		*raw = original
	}
}

func TestNativeProfileProofBinding(t *testing.T) {
	c, pair := syntheticClients(t)
	ctx := t.Context()
	first, err := open(ctx, c, pair, instance.Installing)
	must(t, err)
	defer first.close()
	mock, _ := fixture(t, false)
	mock.binding = first.binding
	p, err := mock.check()
	must(t, err)
	c.Cluster.Trust.Pending = instance.StartingEtcd
	for _, ca := range []string{"talos", "kubernetes"} {
		changed := c
		if ca == "talos" {
			changed.Cluster.Trust.TalosCA = "sha256:" + strings.Repeat("c", 64)
		} else {
			changed.Cluster.Trust.KubernetesCA = "sha256:" + strings.Repeat("d", 64)
		}
		if err := Bootstrap(ctx, changed, pair, p, currentReservation); !errors.Is(err, ErrProfile) {
			t.Fatal("wrong CA accepted", err)
		}
	}
	second, err := open(ctx, c, pair, instance.StartingEtcd)
	must(t, err)
	defer second.close()
	if first.binding != second.binding {
		t.Fatal("proof was not bound to the same clients")
	}
}
