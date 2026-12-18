package profile

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"maps"
	"net/netip"
	"os/exec"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/integrations/recovery"
)

func TestRuntimeCurrentPairNeedsNoSigningAuthority(t *testing.T) {
	f := newFixture(t)
	f.seal(t)
	f.replaceArchive(t, func(files map[string][]byte) { delete(files, "talos-secrets.yaml") })
	normal := f.cleanHome(t)
	c, err := config(f.root)
	must(t, err)
	before := capture(t, f.root, f.profile)
	original, err := Open(f.root, c)
	must(t, err)
	defer original.Close()
	s, err := OpenRuntime(t.Context(), f.root, c, func(Reissued) bool {
		t.Fatal("requested permission to reissue current credentials")
		return false
	})
	must(t, err)
	defer s.Close()
	if s.temp != "" || s.box.recipient != nil || !maps.EqualFunc(s.files, original.files, bytes.Equal) {
		t.Fatal("ordinary session changed")
	}
	absent(t, normal)
	assertSame(t, before, f.root, f.profile)
}

func TestRuntimeReplacesOnlyExpiredClients(t *testing.T) {
	for _, expired := range []string{"talosconfig", "kubeconfig"} {
		t.Run(expired, func(t *testing.T) {
			f := newFixture(t)
			f.seal(t)
			f.cleanHome(t)
			c, err := config(f.root)
			must(t, err)
			original := map[string][]byte{
				"talosconfig": f.talosConfig(f.tc.signedClient(t, roleTemplate(true, expired == "talosconfig"))),
				"kubeconfig":  f.kubeConfig(f.kc.signedClient(t, roleTemplate(false, expired == "kubeconfig"))),
			}
			f.replaceArchive(t, func(files map[string][]byte) { maps.Copy(files, original) })
			before := capture(t, f.root, f.profile)
			var plan Reissued
			s, err := OpenRuntime(t.Context(), f.root, c, func(summary Reissued) bool {
				plan = summary
				return true
			})
			must(t, err)
			defer s.Close()
			must(t, validateClients(c, s.files))
			if s.installationMatches(c) {
				t.Fatal("runtime renewal authorized an installation checkpoint")
			}
			for name, data := range original {
				if bytes.Equal(s.files[name], data) == (name == expired) {
					t.Fatal("changed the wrong client")
				}
			}
			tc := outputLeaf(t, s.files["talosconfig"], true)
			kc := outputLeaf(t, s.files["kubeconfig"], false)
			if plan.Talos != (expired == "talosconfig") || plan.Kubernetes != (expired == "kubeconfig") ||
				!plan.Expires.Equal(earlier(tc.NotAfter, kc.NotAfter)) {
				t.Fatal("authorization did not describe the resulting pair")
			}
			if _, err := Open(f.root, c); err == nil {
				t.Fatal("ordinary recovery accepted the expired pair")
			}
			assertSame(t, before, f.root, f.profile)
		})
	}
}

func TestRuntimeNoImplicitAuthorization(t *testing.T) {
	f := newFixture(t)
	f.seal(t)
	f.cleanHome(t)
	c, err := config(f.root)
	must(t, err)
	f.replaceArchive(t, func(files map[string][]byte) {
		files["talosconfig"] = f.talosConfig(f.tc.signedClient(t, roleTemplate(true, true)))
		files["kubeconfig"] = f.kubeConfig(f.kc.signedClient(t, roleTemplate(false, true)))
	})
	before := capture(t, f.root, f.profile)
	for _, mode := range []string{"nil", "refused", "cancelled", "cancelled-during-review"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			calls := 0
			authorize := func(Reissued) bool {
				calls++
				if mode == "cancelled-during-review" {
					cancel()
				}
				return mode != "refused"
			}
			if mode == "nil" {
				authorize = nil
			}
			if mode == "cancelled" {
				cancel()
			}
			s, err := OpenRuntime(ctx, f.root, c, authorize)
			if s != nil || err == nil || ctx.Err() != nil && !errors.Is(err, context.Canceled) {
				t.Fatal("invalid approval or cancellation handling")
			}
			want := 0
			if mode == "refused" || mode == "cancelled-during-review" {
				want = 1
			}
			if calls != want {
				t.Fatalf("got %d authorization calls, want %d", calls, want)
			}
			assertSame(t, before, f.root, f.profile)
		})
	}
}

func TestRuntimeRequiresVerifiedHistoryBeforeApproval(t *testing.T) {
	f := newFixture(t)
	reject := func(c intent.Config) {
		t.Helper()
		if s, err := OpenRuntime(t.Context(), f.root, c, func(Reissued) bool {
			t.Fatal("unverified clients reached authorization")
			return true
		}); err == nil || s != nil {
			t.Fatal("accepted invalid runtime input")
		}
	}
	c, err := config(f.root)
	must(t, err)
	reject(c) // Unbound instance.
	f.seal(t)
	f.cleanHome(t)
	c, err = config(f.root)
	must(t, err)
	pending := c
	pending.Cluster.Trust.SystemUID, pending.Cluster.Trust.Pending = "", intent.Booting
	reject(pending)
	stale := c
	stale.Cluster.Flux = "v2.10.1"
	reject(stale)
	path := f.keyringPath(t)
	original := load(t, path)
	for _, variant := range []string{"no-clients", "no-signers", "wrong-CA", "host", "authority", "endpoint", "wrong-key", "wrong-issuer"} {
		t.Run(variant, func(t *testing.T) {
			store(t, path, original)
			f.replaceArchive(t, func(files map[string][]byte) {
				tp := f.tc.signedClient(t, roleTemplate(true, true))
				kp := f.kc.signedClient(t, roleTemplate(false, true))
				files["talosconfig"], files["kubeconfig"] = f.talosConfig(tp), f.kubeConfig(kp)
				switch variant {
				case "no-clients":
					delete(files, "talosconfig")
					delete(files, "kubeconfig")
				case "no-signers":
					delete(files, "talos-secrets.yaml")
				case "wrong-CA":
					files["talos-secrets.yaml"] = bytes.Replace(f.secrets, []byte(f.tc.cert), []byte(f.kc.cert), 1)
				case "host":
					files["known_hosts"] = bytes.Replace(files["known_hosts"], []byte("github.com"), []byte("wrong.invalid"), 1)
				case "authority":
					files["authority.json"] = []byte("{}")
				case "endpoint":
					files["kubeconfig"] = bytes.Replace(files["kubeconfig"], []byte("192.0.2.10"), []byte("192.0.2.11"), 1)
				case "wrong-key":
					kp.key = tp.key
					files["kubeconfig"] = f.kubeConfig(kp)
				case "wrong-issuer":
					files["kubeconfig"] = f.kubeConfig(f.tc.signedClient(t, roleTemplate(false, true)))
				}
			})
			before := capture(t, f.root, f.profile)
			reject(c)
			assertSame(t, before, f.root, f.profile)
		})
	}
}

func TestRuntimeNativeClientsAfterExpiry(t *testing.T) {
	if testing.Short() {
		t.Skip("full-cost passphrase derivations")
	}
	if _, err := exec.LookPath("talosctl"); err != nil {
		t.Skip("requires local talosctl")
	}
	// Generate both credentials exactly as an installation does. Only the
	// public inventory and encrypted Keyring go into the simulated checkout.
	c, err := intent.Load("../../../examples/chomage.yaml")
	must(t, err)
	c.Cluster.Name = fixtureName
	export, err := talosconfig.NewSecrets(t.Context(), c.Cluster.Talos)
	must(t, err)
	defer clear(export)
	pins, tc, kc, err := talosconfig.InitialClients(t.Context(), talosconfig.Request{
		Name: fixtureName, TalosVersion: c.Cluster.Talos, KubernetesVersion: c.Cluster.Kubernetes,
		Endpoint: netip.MustParseAddr(c.Machines["beacon"].Address), Role: "controlplane", Secrets: export,
	})
	must(t, err)
	pins.SystemUID = c.Cluster.Trust.SystemUID
	c.Cluster.Trust = pins
	oldT, oldK := outputLeaf(t, tc, true), outputLeaf(t, kc, false)
	files := map[string][]byte{"talos-secrets.yaml": export, "talosconfig": tc, "kubeconfig": kc}
	defer wipe(files)
	must(t, populate(c, files, InitialKeys{}))
	secret := rand.Text()
	rec, id, err := recovery.Passphrase([]byte(secret))
	must(t, err)
	ring, err := sealed(c, lockbox{recipient: rec, identity: id}, files)
	must(t, err)
	wipe(files)
	docs, err := intent.Split(c)
	must(t, err)
	must(t, docs.Put("Keyring", fixtureName, "recovery.yaml", ring))
	root, home := t.TempDir(), t.TempDir()
	for name, data := range docs {
		store(t, filepath.Join(root, name), data)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	for _, k := range []string{"CHOMAGE_RECOVERY_IDENTITY", "KUBECONFIG", "TALOSCONFIG", "SSH_AUTH_SOCK"} {
		t.Setenv(k, "")
	}
	before := capture(t, root, home)
	supplyPassword(t, secret) // One descriptor. The first read closes it.
	// Advance only this test's clock past both native certificates.
	synctest.Test(t, func(t *testing.T) {
		end := oldT.NotAfter
		if oldK.NotAfter.After(end) {
			end = oldK.NotAfter
		}
		time.Sleep(time.Until(end.Add(time.Hour)))
		var calls int
		s, err := OpenRuntime(t.Context(), root, c, func(plan Reissued) bool {
			calls++
			return plan.Talos && plan.Kubernetes && plan.Expires.Equal(time.Now().Add(24*time.Hour))
		})
		must(t, err)
		defer s.Close()
		if calls != 1 || s.temp != "" || s.HasPublisher() {
			t.Fatal("unexpected authorization, projection or grant")
		}
		opened := maps.Clone(s.files)
		newT, newK := outputLeaf(t, opened["talosconfig"], true), outputLeaf(t, opened["kubeconfig"], false)
		if !bytes.Equal(oldT.RawSubject, newT.RawSubject) || !bytes.Equal(oldK.RawSubject, newK.RawSubject) ||
			bytes.Equal(oldT.RawSubjectPublicKeyInfo, newT.RawSubjectPublicKeyInfo) ||
			bytes.Equal(oldK.RawSubjectPublicKeyInfo, newK.RawSubjectPublicKeyInfo) {
			t.Fatal("native subjects changed or keys reused")
		}
		dir, err := s.Runtime()
		must(t, err)
		_, err = observe.InDirectory(c, dir)
		must(t, err)
		for _, name := range []string{"authority.json", "talos-secrets.yaml", "ssh", "dashboard-writer", "delivery.json"} {
			absent(t, filepath.Join(dir, name))
		}
		s.Close()
		absent(t, filepath.Dir(dir))
		for _, data := range opened {
			if !bytes.Equal(data, make([]byte, len(data))) {
				t.Fatal("session retained client material")
			}
		}
	})
	assertSame(t, before, root, home)
}
