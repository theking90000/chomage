package profile

import (
	"bytes"
	"context"
	"crypto/rand"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/theking90000/chomage/integrations/recovery"
	"golang.org/x/sys/unix"
)

// Use the same non-interactive entry point as an external password manager.
func supplyPassword(t *testing.T, secret string) {
	t.Helper()
	r, w, err := os.Pipe()
	must(t, err)
	fd, err := unix.Dup(int(r.Fd()))
	must(t, err)
	unix.CloseOnExec(fd)
	must(t, r.Close())
	_, err = w.WriteString(secret + "\n")
	must(t, err)
	must(t, w.Close())
	t.Setenv("CHOMAGE_PASSPHRASE_FD", strconv.Itoa(fd))
}

func TestPasswordOnlyRestoration(t *testing.T) {
	f := newFixture(t)
	f.seal(t)
	must(t, Seal(t.Context(), f.root, Options{GenerateWriter: "dashboard-writer"}))
	before := capture(t, f.profile, f.offline)
	old, err := recovery.Identity(load(t, f.offline))
	must(t, err)
	previous := f.cipher(t)
	expected, _, err := recovery.OpenKeys(fixtureName, previous, old)
	must(t, err)
	secret := rand.Text()
	supplyPassword(t, secret)
	changed, err := UsePassword(t.Context(), f.root)
	must(t, err)
	if !changed {
		t.Fatal("did not convert")
	}
	assertSame(t, before, f.profile, f.offline)
	cipher := f.cipher(t)
	if bytes.Contains(load(t, f.keyringPath(t)), []byte(secret)) || bytes.Contains(cipher["recovery"], []byte(secret)) || bytes.Equal(previous["recovery"], cipher["recovery"]) {
		t.Fatal("invalid conversion")
	}
	if _, _, err = recovery.OpenKeys(fixtureName, cipher, old); err == nil {
		t.Fatal("old key still accepted by new archive")
	}
	_, id, err := recovery.Passphrase([]byte(secret))
	must(t, err)
	got, _, err := recovery.OpenKeys(fixtureName, cipher, id)
	must(t, err)
	if !maps.EqualFunc(got, expected, bytes.Equal) {
		t.Fatal("conversion changed the contents")
	}
	profile := f.cleanHome(t)
	t.Setenv("CHOMAGE_RECOVERY_IDENTITY", "")
	supplyPassword(t, rand.Text())
	if _, err = Check(f.root, true); err == nil {
		t.Fatal("accepted wrong password")
	}
	absent(t, profile)
	supplyPassword(t, secret)
	c, err := config(f.root)
	must(t, err)
	must(t, Activate(f.path, c, true))
	for k, data := range privateProfile(expected) {
		if !bytes.Equal(load(t, filepath.Join(profile, k)), data) {
			t.Fatal("restoration mismatch")
		}
	}
	absent(t, filepath.Join(profile, "talos-secrets.yaml"))
	absent(t, filepath.Join(profile, "authority.json"))
	restored := capture(t, f.root, profile)
	supplyPassword(t, secret)
	changed, err = UsePassword(t.Context(), f.root)
	must(t, err)
	if changed {
		t.Fatal("already protected archive rewritten")
	}
	assertSame(t, restored, f.root, profile)
}

func TestFailedPasswordChangeKeepsOriginal(t *testing.T) {
	f := newFixture(t)
	f.seal(t)
	before := capture(t, f.root, f.profile)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := UsePassword(ctx, f.root); err == nil {
		t.Fatal("cancelled conversion")
	}
	guard, err := lock(f.root)
	must(t, err)
	if _, err = UsePassword(t.Context(), f.root); err == nil {
		t.Fatal("concurrent conversion")
	}
	must(t, guard.Close())
	supplyPassword(t, "too short")
	if _, err = UsePassword(t.Context(), f.root); err == nil {
		t.Fatal("accepted short password")
	}
	assertSame(t, before, f.root, f.profile)
	_, err = Check(f.root, false)
	must(t, err)
}
