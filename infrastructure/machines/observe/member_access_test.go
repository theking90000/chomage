package observe

import (
	"bytes"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
)

func TestNativeMemberObservationUsesOnlyTheVerifiedHub(t *testing.T) {
	t.Run("legacy", func(t *testing.T) { checkHubClients(t, hubIP) })
	t.Run("operator", func(t *testing.T) { checkHubClients(t, hubNodeIP) })
}

func checkHubClients(t *testing.T, endpoint string) {
	t.Helper()
	ctx := t.Context()
	c := memberIntent(t, intent.Installing)
	if endpoint == hubNodeIP {
		c.Tunnel.Operator = testOperator(t)
	}
	secrets, err := talosconfig.NewSecrets(ctx, c.Cluster.Talos)
	mustMember(t, err)
	defer clear(secrets)
	trust, tc, kc, err := talosconfig.InitialClients(ctx, talosconfig.Request{
		Name: c.Cluster.Name, Role: "controlplane", Endpoint: netip.MustParseAddr(endpoint),
		TalosVersion: c.Cluster.Talos, KubernetesVersion: c.Cluster.Kubernetes, Secrets: secrets,
	})
	mustMember(t, err)
	defer clear(tc)
	defer clear(kc)
	c.Cluster.Trust.TalosCA, c.Cluster.Trust.KubernetesCA = trust.TalosCA, trust.KubernetesCA
	prior, desired := memberViews(t, c)
	if endpoint == hubNodeIP {
		checkOperatorProfiles(t, c, tc, kc)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "talosconfig")
	mustMember(t, os.WriteFile(path, tc, 0600))
	mustMember(t, os.WriteFile(filepath.Join(dir, "kubeconfig"), kc, 0600))
	a, err := InDirectory(prior, dir)
	mustMember(t, err)
	raw, context, err := a.TalosClient()
	mustMember(t, err)
	defer clear(raw)
	if !bytes.Equal(raw, tc) || context != c.Cluster.Name {
		t.Fatal("returned the wrong Talos client")
	}
	t.Setenv("PATH", t.TempDir())
	if a.talosHub != endpoint {
		t.Fatal("incorrect native endpoint")
	}
	if _, err := a.native.kubernetes(); err != nil {
		t.Fatal(err)
	}
	f := memberTranscript(t, prior)
	_, err = buildCheck(t, prior, nil).observe(ctx, f)
	mustMember(t, err)
	check := extensionCheck(t, c, map[string]bool{"beacon": true})
	if _, err := check.observe(ctx, f); !errors.Is(err, ErrJoinPending) {
		t.Fatal("previous peers", err)
	}
	f.setPeers(desired, "beacon")
	_, err = check.observe(ctx, f)
	mustMember(t, err)
	if boot, err := buildCheck(t, c, nil).observe(ctx, memberTranscript(t, desired)); err != nil || boot != westBoot {
		t.Fatal("joined worker", err)
	}
	mustMember(t, os.WriteFile(path, []byte("UNPRINTABLE"), 0600))
	if !bytes.Equal(raw, tc) {
		t.Fatal("credential was reopened after verification")
	}
	if data, context, err := a.TalosClient(); data != nil || context != "" || !errors.Is(err, ErrProfile) {
		t.Fatal("credential substitution", err)
	}
	if boot, err := a.Joined(ctx, c); boot != "" || !errors.Is(err, ErrProfile) {
		t.Fatal("changed credentials allowed worker verification", err)
	}
}

func checkOperatorProfiles(t *testing.T, c intent.Config, tc, kc []byte) {
	t.Helper()
	var talos talosFile
	var kube kubeFile
	_, err := parseAccess(tc, &talos)
	mustMember(t, err)
	_, err = parseAccess(kc, &kube)
	mustMember(t, err)
	for _, row := range []struct {
		name             string
		endpoints, nodes []string
		server           string
		valid            bool
	}{
		{"private nodes", []string{hubNodeIP}, []string{hubNodeIP, eastIP}, hubNodeIP, true},
		{"public hub", []string{hubIP}, nil, hubNodeIP, false},
		{"public fallback", []string{hubNodeIP, hubIP}, nil, hubNodeIP, false},
		{"worker endpoint", []string{eastIP}, nil, hubNodeIP, false},
		{"worker management address", []string{hubNodeIP}, []string{c.Machines["east"].Address}, hubNodeIP, false},
		{"operator node", []string{hubNodeIP}, []string{c.Tunnel.Operator.Address}, hubNodeIP, false},
		{"unassigned node", []string{hubNodeIP}, []string{""}, hubNodeIP, false},
		{"public Kubernetes server", []string{hubNodeIP}, nil, hubIP, false},
		{"worker Kubernetes server", []string{hubNodeIP}, nil, eastIP, false},
	} {
		ctx := talos.Contexts[talos.Context]
		ctx.Endpoints, ctx.Nodes = row.endpoints, row.nodes
		talos.Contexts[talos.Context] = ctx
		kube.Clusters[0].Cluster.Server = "https://" + row.server + ":6443"
		a, err := verify(c, Access{}, talos, kube, time.Time{}, time.Time{})
		if (err == nil) != row.valid || row.valid && a.talosHub != hubNodeIP {
			t.Fatal("wrong client profile decision", row.name, err)
		}
	}
}

func TestOperatorHubRejectsManagementAsRPCSource(t *testing.T) {
	c := memberIntent(t, intent.Prepared)
	c.Tunnel.Operator = testOperator(t)
	prior, _ := memberViews(t, c)
	for _, kind := range []string{bootQuery, "version --json", observedLinks, observedAddresses, observedRoutes, voterQuery, "etcd members"} {
		t.Run(kind, func(t *testing.T) {
			f := memberTranscript(t, prior)
			replaceMember(t, f.talosData[hubNodeIP], kind, hubNodeIP, hubIP)
			requireMemberFailure(t, buildCheck(t, prior, nil), f)
			for _, call := range f.calls {
				if strings.HasPrefix(call, eastIP+" ") || strings.HasPrefix(call, hubIP+" ") {
					t.Fatal("unverified proxy or management fallback")
				}
			}
		})
	}
}
