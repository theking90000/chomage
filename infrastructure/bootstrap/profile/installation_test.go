package profile

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"maps"
	"os/exec"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
)

func TestInteractiveFirstIntentAndOnePassword(t *testing.T) {
	if testing.Short() {
		t.Skip("full-cost passphrase derivations")
	}
	if _, err := exec.LookPath("talosctl"); err != nil {
		t.Skip("requires local talosctl")
	}
	f := newFixture(t)
	c, err := config(f.root)
	must(t, err)
	c.Machines = map[string]intent.Machine{}
	pass := rand.Text()
	supplyPassword(t, pass)
	s, initial, err := New(t.Context(), t.TempDir(), c, "passphrase", InitialKeys{Publisher: true, Dashboard: true})
	must(t, err)
	s.Close()
	root := desiredCopy(t, c, initial)
	f.cleanHome(t)
	t.Setenv("CHOMAGE_RECOVERY_IDENTITY", "")
	supplyPassword(t, pass)
	before := capture(t, root, f.profile)
	s, err = OpenDesired(t.Context(), root, c)
	must(t, err)
	defer s.Close()
	_, same, err := s.Intent(t.Context(), c)
	must(t, err)
	if !maps.Equal(initial, same) {
		t.Fatal("rewrapped empty instance")
	}
	c.Machines["cp"] = intent.Machine{Role: "controlplane", Address: "192.0.2.10"}
	c.Machines["west"] = intent.Machine{Role: "worker", Address: "192.0.2.11"}
	c.Tunnel = &intent.Tunnel{Name: "test", Hub: "cp", Endpoint: "203.0.113.1:51820", Subnet: "10.68.0.0/24"}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, k, e := s.Intent(ctx, c); e == nil || k != nil {
		t.Fatal("accepted cancelled request")
	}
	next, ring, err := s.Intent(t.Context(), c)
	must(t, err)
	if c.Tunnel.Peers != nil || c.Tunnel.Operator != nil || len(next.Tunnel.Peers) != 2 || next.Tunnel.Operator == nil || !reflect.DeepEqual(next.Machines, c.Machines) || next.Cluster.Trust != (intent.Trust{}) {
		t.Fatal("issued hardware or altered the declaration")
	}
	if !preserved(initial, ring) || len(ring) != len(initial)+5 {
		t.Fatal("expected 2 clients and 3 WireGuard identities")
	}
	if s.Verify(root, next) == nil {
		t.Fatal("accepted unpublished proposal")
	}
	assertSame(t, before, root, f.profile)
	published := desiredCopy(t, next, ring)
	must(t, s.Verify(published, next))
	s.Close()
	f.cleanHome(t)
	t.Setenv("CHOMAGE_RECOVERY_IDENTITY", "")
	supplyPassword(t, pass)
	s2, err := OpenDesired(t.Context(), published, next)
	must(t, err)
	defer s2.Close()
	checkClientEndpoint(t, s2.files["talosconfig"], s2.files["kubeconfig"], "10.68.0.1")
	pins, err := s2.Pins(next)
	must(t, err)
	if !intent.Digest(pins.TalosCA) || !intent.Digest(pins.KubernetesCA) || pins.SystemUID != "" || pins.Pending != "" {
		t.Fatal("live state returned with CA pins")
	}
	again, same, err := s2.Intent(t.Context(), next)
	must(t, err)
	if !reflect.DeepEqual(again, next) || !maps.Equal(ring, same) {
		t.Fatal("repeated intent changed keys")
	}
}

func TestDesiredNoOpAndTemporaryClients(t *testing.T) {
	for _, tunnel := range []bool{false, true} {
		f, c, ring, expiry := nativeDesired(t, "", tunnel)
		before := capture(t, f.root, f.profile)
		summary, err := Check(f.root, false)
		must(t, err)
		if !summary.Platform || !summary.Signers || !summary.Publisher {
			t.Fatal("incomplete recovery")
		}
		synctest.Test(t, func(t *testing.T) {
			time.Sleep(time.Until(expiry.Add(time.Hour)))
			s, err := OpenDesired(t.Context(), f.root, c)
			must(t, err)
			defer s.Close()
			next, same, err := s.Intent(t.Context(), c)
			must(t, err)
			if !maps.Equal(ring, same) || !reflect.DeepEqual(c, next) {
				t.Fatal("expired clients churned Git")
			}
			pins, err := s.Pins(c)
			must(t, err)
			if len(s.pending) != 0 || s.temp != "" {
				t.Fatal("read-only validation issued or installed keys")
			}
			access := c
			access.Cluster.Trust = pins
			for _, tool := range []string{"talosctl", "kubectl"} {
				fd, err := s.ClientFile(access, tool)
				must(t, err)
				must(t, fd.Close())
			}
			if len(s.pending) != 2 {
				t.Fatal("missing temporary client pair")
			}
			for name, raw := range s.pending {
				if bytes.Equal(s.files[name], raw) || !time.Now().Before(outputLeaf(t, raw, name == "talosconfig").NotAfter) {
					t.Fatal("invalid transient client")
				}
			}
			_, err = s.Runtime()
			must(t, err)
			must(t, s.Verify(f.root, c))
			_, same, err = s.Intent(t.Context(), c)
			must(t, err)
			if !maps.Equal(ring, same) {
				t.Fatal("temporary clients reached Git")
			}
		})
		assertSame(t, before, f.root, f.profile)
	}
}

func TestLegacyAuthorityProposal(t *testing.T) {
	f, c, _, _ := nativeDesired(t, "", false)
	s, err := OpenDesired(t.Context(), f.root, c)
	must(t, err)
	defer s.Close()
	pins, err := s.Pins(c)
	must(t, err)
	for _, phase := range []string{intent.Prepared, intent.Installing, intent.StartingEtcd, ""} {
		legacy := c
		legacy.Cluster.Trust = pins
		legacy.Cluster.Trust.Pending = phase
		if phase == "" {
			legacy.Cluster.Trust.SystemUID = "9ccf66eb-8197-495a-8a46-41edefb7b17e"
		}
		candidate := maps.Clone(s.files)
		candidate["authority.json"] = authority(legacy)
		old, err := sealed(legacy, &s.box, candidate)
		must(t, err)
		root := desiredCopy(t, legacy, old)
		before := capture(t, root)
		if invalid, e := OpenDesired(t.Context(), desiredCopy(t, c, old), c); e == nil || invalid != nil {
			t.Fatal("accepted stripped legacy trust")
		}
		original, err := OpenDesired(t.Context(), root, legacy)
		must(t, err)
		must(t, original.Verify(root, legacy))
		next, ring, err := original.Intent(t.Context(), legacy)
		must(t, err)
		if !reflect.DeepEqual(next, c) || len(ring) != len(old) || !preserved(old, ring) || old["recovery"] == ring["recovery"] {
			t.Fatal("expected only a new recovery index")
		}
		assertSame(t, before, root)
		newRoot := desiredCopy(t, next, ring)
		must(t, original.Verify(newRoot, next))
		original.Close()
	}
}

func TestDesiredRuntimeHub(t *testing.T) {
	f, c, ring, _ := nativeDesired(t, "", true)
	s, err := OpenDesired(t.Context(), f.root, c)
	must(t, err)
	defer s.Close()
	runtime := c
	runtime.Cluster.Trust, err = s.Pins(c)
	must(t, err)
	runtime.Cluster.Trust.Pending = intent.Installing
	for _, bad := range []func(*intent.Config){
		func(x *intent.Config) { x.Cluster.Trust.TalosCA = x.Cluster.Trust.KubernetesCA },
		func(x *intent.Config) { m := x.Machines["cp"]; m.Identity.Disk = "/dev/vdb"; x.Machines["cp"] = m },
		func(x *intent.Config) { m := x.Machines["cp"]; m.Address = "192.0.2.99"; x.Machines["cp"] = m },
		func(x *intent.Config) { net := *x.Tunnel; net.Endpoint = "192.0.2.99:51820"; x.Tunnel = &net },
		func(x *intent.Config) { x.Cluster.Trust.Pending = intent.Prepared },
	} {
		x := runtime
		x.Machines = maps.Clone(runtime.Machines)
		bad(&x)
		if raw, e := s.MachineConfig(t.Context(), x); e == nil || raw != nil {
			t.Fatal("accepted changed machine intent")
		}
	}
	raw, err := s.MachineConfig(t.Context(), runtime)
	must(t, err)
	defer clear(raw)
	r, err := talosconfig.SingleRequest(runtime)
	must(t, err)
	must(t, talosconfig.VerifySingle(runtime, r.Installer, raw))
	operator, err := s.OperatorKey(runtime)
	must(t, err)
	defer clear(operator)
	if bytes.Contains(raw, []byte(base64.StdEncoding.EncodeToString(operator))) {
		t.Fatal("operator private key reached the control plane")
	}
	for old, replacement := range map[string]string{
		"10.68.0.1": "10.68.0.5", "51820": "51821", "192.0.2.10": "192.0.2.3",
		"vxlan": "host-gw", "wg0": "wg1", "privateKey: ": "privateKey: invalid",
		"subnet: " + r.AdminIPv4.String(): "subnet: 0.0.0.0/0",
	} {
		changed := bytes.ReplaceAll(raw, []byte(old), []byte(replacement))
		if bytes.Equal(raw, changed) || talosconfig.VerifySingle(runtime, r.Installer, changed) == nil {
			t.Fatal("accepted changed network field", old)
		}
		clear(changed)
	}
	got, err := readKeys(f.root)
	must(t, err)
	if !maps.Equal(got, ring) {
		t.Fatal("rendering changed Git")
	}
}

func preserved(first, next intent.KeySet) bool {
	for name, key := range first {
		if name != "recovery" && next[name] != key {
			return false
		}
	}
	return true
}
