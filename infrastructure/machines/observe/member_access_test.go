package observe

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

func (f *memberFake) tools(dir string) {
	f.t.Helper()
	respond := func(body *strings.Builder, key, value string) {
		if strings.Contains(key+value, "'") {
			f.t.Fatal("invalid fixture text")
		}
		fmt.Fprintf(body, "'%s') printf '%%s' '%s';;\n", key, value)
	}
	var talos, kube strings.Builder
	talos.WriteString(`#!/bin/sh
set -eu
[ "$1 $2 $3 $4 $5 $6 $7" = "--talosconfig $TALOSCONFIG --context workshop --endpoints 192.0.2.10 --nodes" ] || exit 1
shift 7
case "$*" in
`)
	for ip, responses := range f.talosData {
		for key, value := range responses {
			respond(&talos, ip+" "+key, value)
		}
	}
	kube.WriteString(`#!/bin/sh
set -eu
[ "$1 $2 $3 $4 $5 $6 $7" = "--kubeconfig $KUBECONFIG --context admin@workshop --request-timeout=10s get --raw" ] || exit 1
shift 7
case "$*" in
`)
	for key, value := range f.kubeData {
		respond(&kube, key, value)
	}
	for tool, body := range map[string]*strings.Builder{"talosctl": &talos, "kubectl-1.37": &kube} {
		body.WriteString("*) exit 2;;\nesac\n")
		mustMember(f.t, os.WriteFile(filepath.Join(dir, tool), []byte(body.String()), 0700))
	}
}

func TestPublicMemberObservationUsesOnlyTheVerifiedHub(t *testing.T) {
	if _, err := exec.LookPath("talosctl"); err != nil || testing.Short() {
		t.Skip("requires local talosctl v1.14.8 for synthetic credentials")
	}
	ctx := t.Context()
	c := memberIntent(t, intent.Booting)
	secrets, err := talosconfig.NewSecrets(ctx, c.Cluster.Talos)
	mustMember(t, err)
	defer clear(secrets)
	trust, tc, kc, err := talosconfig.InitialClients(ctx, talosconfig.Request{
		Name: c.Cluster.Name, Role: "controlplane", Endpoint: netip.MustParseAddr(hubIP),
		TalosVersion: c.Cluster.Talos, KubernetesVersion: c.Cluster.Kubernetes, Secrets: secrets,
	})
	mustMember(t, err)
	defer clear(tc)
	defer clear(kc)
	c.Cluster.Trust.TalosCA, c.Cluster.Trust.KubernetesCA = trust.TalosCA, trust.KubernetesCA
	prior, desired := memberViews(t, c)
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
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	t.Setenv("KUBECONFIG", "UNPRINTABLE")
	t.Setenv("TALOSCONFIG", "UNPRINTABLE")
	f := memberTranscript(t, prior)
	f.tools(bin)
	mustMember(t, a.CheckMembers(ctx, prior, nil))
	if err := a.CheckMembers(ctx, c, map[string]bool{"beacon": true}); !errors.Is(err, ErrJoinPending) {
		t.Fatal("previous peers", err)
	}
	f.setPeers(desired, "beacon")
	f.tools(bin)
	mustMember(t, a.CheckMembers(ctx, c, map[string]bool{"beacon": true}))
	c.Cluster.Trust.Pending = intent.Installing
	memberTranscript(t, desired).tools(bin)
	if boot, err := a.Joined(ctx, c); err != nil || boot != westBoot {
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
