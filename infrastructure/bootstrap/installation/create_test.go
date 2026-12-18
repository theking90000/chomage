package installation

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/machines/debian"
)

func TestLocalDeclarationsNeedNeitherCredentialsNorNetwork(t *testing.T) {
	c, session, j, remote := fixture(t)
	session.Close()
	before, err := intent.ReadFiles(j.checkout.Directory())
	must(t, err)
	head := remote.head
	add := func(kind, path string, input ...string) {
		t.Helper()
		ui := answers(input...)
		var out bytes.Buffer
		ui.out = &out
		prev := j.checkout.Revision()
		c, err = ui.declare(t.Context(), &j.checkout, c, kind)
		must(t, err)
		must(t, j.checkout.Clean(t.Context(), c))
		if !strings.Contains(out.String(), path) || j.checkout.Revision() == prev || remote.writes != 0 || remote.head != head {
			t.Fatal("expected a local commit only", out.String())
		}
	}
	add("", "beacon-1.yaml", "", "", "192.0.2.10:2222", "root")
	if m := c.Machines["beacon"]; !m.NeedsDiscovery() || m.Role != "controlplane" || m.Provisioning == nil ||
		*m.Provisioning != (intent.Provisioning{User: "root", Port: 2222}) {
		t.Fatal("invalid draft")
	}
	add("", "backbone.yaml", "", "", "", "")
	if c.Tunnel.Hub != "beacon" || c.Tunnel.Endpoint != "192.0.2.10:51820" || c.Tunnel.Subnet != "10.68.0.0/24" || c.Tunnel.Peers != nil {
		t.Fatal("expected only the declared Tunnel fields")
	}
	add("machine", "west.yaml", "west", "192.168.10.11", "")
	if m := c.Machines["west"]; !m.NeedsDiscovery() || m.Role != "worker" || m.Provisioning.User != "debian" {
		t.Fatal("invalid worker declaration")
	}
	after, err := intent.ReadFiles(j.checkout.Directory())
	must(t, err)
	if len(after) != len(before)+3 || !bytes.Equal(before["beacon.yaml"], after["beacon.yaml"]) {
		t.Fatal("overwrote the existing stream or changed the Keyring")
	}
	for kind, input := range map[string][]string{"machine": {"west", "192.0.2.20", ""}, "tunnel": {}, "keyring": {}} {
		prev := j.checkout
		got, err := answers(input...).declare(t.Context(), &j.checkout, c, kind)
		if err == nil || prev != j.checkout || !reflect.DeepEqual(got, c) {
			t.Fatal("invalid request affected the repository")
		}
		must(t, j.checkout.Clean(t.Context(), c))
	}
}

func TestDeclarationSurvivesFailedDiscovery(t *testing.T) {
	d := simulate(t)
	prior := d.ops.inspect
	d.ops.inspect = func(ctx context.Context, target debian.Target, key []byte) (debian.Facts, error) {
		if d.remote.writes != 1 || d.remote.head != d.git.checkout.Revision() {
			t.Fatal("reached SSH without publishing reviewed YAML first")
		}
		facts, err := prior(ctx, target, key)
		facts.ExtraStorage = true
		return facts, err
	}
	if _, err := d.run(t.Context()); !errors.Is(err, debian.ErrPrerequisite) || len(d.effects) != 0 {
		t.Fatal("failed storage check authorized an effect", err)
	}
	d.ops.inspect = prior
	var out bytes.Buffer
	d.restart(t, answers("provider", ""))
	d.ui.out = &out
	if !d.current.Machines["beacon"].NeedsDiscovery() || d.current.Cluster.Trust != (intent.Trust{}) {
		t.Fatal("unapproved discovery changed trust")
	}
	if _, err := d.run(t.Context()); !errors.Is(err, errCancelled) || d.remote.writes != 1 ||
		strings.Contains(out.String(), "First control plane") || strings.Contains(out.String(), "Account with") || !strings.Contains(out.String(), "enroll beacon") {
		t.Fatal("did not resume at the fingerprint", err)
	}
}

func TestDeclinePublishingPreservesLocalDraft(t *testing.T) {
	d := simulate(t)
	d.ui = answers("beacon", "192.0.2.10", "", "yes", "", "", "", "")
	d.ops.host = func(context.Context, string, uint16, string) (string, error) {
		t.Fatal("contacted guest")
		return "", nil
	}
	if _, err := d.run(t.Context()); !errors.Is(err, errCancelled) || d.remote.writes != 0 ||
		d.remote.head == d.git.checkout.Revision() || d.current.Tunnel == nil || !d.current.Machines["beacon"].NeedsDiscovery() {
		t.Fatal("did not preserve local declarations", err)
	}
	d.restart(t, answers(""))
	must(t, d.git.checkout.Clean(t.Context(), d.current))
	if _, err := d.run(t.Context()); !errors.Is(err, errCancelled) || d.remote.writes != 0 {
		t.Fatal("retried a declined publication", err)
	}
}
