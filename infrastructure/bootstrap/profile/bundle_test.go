package profile

import (
	"bytes"
	"crypto/sha256"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/integrations/recovery"
)

type state struct {
	mode     os.FileMode
	modified time.Time
	digest   [sha256.Size]byte
}

func capture(t *testing.T, roots ...string) map[string]state {
	t.Helper()
	files := map[string]state{}
	for _, root := range roots {
		must(t, filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			s := state{mode: info.Mode(), modified: info.ModTime()}
			if info.Mode().IsRegular() {
				s.digest = sha256.Sum256(load(t, path))
			}
			files[path] = s
			return nil
		}))
	}
	return files
}

func assertSame(t *testing.T, before map[string]state, roots ...string) {
	t.Helper()
	if !maps.Equal(before, capture(t, roots...)) {
		t.Fatal("unexpected file creation, deletion, rewrite or permission change")
	}
}

func TestSealCheckAndActivate(t *testing.T) {
	f := newFixture(t)
	s, err := Check(f.root, false)
	must(t, err)
	if s != (Summary{Flux: true, MachineSSH: true}) {
		t.Fatal("draft falsely reports platform or writer credentials")
	}
	f.seal(t)
	for _, writer := range []string{"git-writer", "dashboard-writer"} {
		must(t, Seal(t.Context(), f.root, Options{GenerateWriter: writer}))
	}
	expected := Summary{Platform: true, Signers: true, Flux: true, Dashboard: true, Publisher: true, MachineSSH: true}
	s, err = Check(f.root, false)
	must(t, err)
	if s != expected {
		t.Fatal("missing recovery assets")
	}
	// Every capability must have a distinct key, including both writers.
	readKey := func(role string) []byte { return load(t, filepath.Join(f.profile, role+".pub")) }
	flux, publisher, dashboard := readKey("flux"), readKey("git-writer"), readKey("dashboard-writer")
	if bytes.Equal(flux, publisher) || bytes.Equal(publisher, dashboard) || bytes.Equal(flux, dashboard) {
		t.Fatal("shared repository key")
	}
	before := capture(t, f.root, f.profile)
	must(t, Seal(t.Context(), f.root, Options{IncludePlatform: true, Signers: bytes.NewReader(f.secrets), GenerateWriter: "dashboard-writer"}))
	assertSame(t, before, f.root, f.profile)
	key := load(t, f.offline)
	id, err := recovery.Identity(key)
	must(t, err)
	sealed, err := recovery.Open(fixtureName, load(t, filepath.Join(f.root, bundle)), id)
	must(t, err)
	if !bytes.Equal(sealed["talos-secrets.yaml"], f.secrets) {
		t.Fatal("Talos signer backup changed")
	}
	for _, sensitive := range [][]byte{key, sealed["sops.agekey"], sealed["flux"], sealed["git-writer"], sealed["dashboard-writer"], []byte(f.tc.key), []byte(f.kc.key), []byte(f.talos.key), []byte(f.kube.key)} {
		for path, s := range before {
			if s.mode.IsRegular() && filepath.IsLocal(mustRel(t, f.root, path)) && bytes.Contains(load(t, path), sensitive) {
				t.Fatal("credential written into the checkout")
			}
		}
	}
	absent(t, filepath.Join(f.profile, "talos-secrets.yaml"))
	absent(t, filepath.Join(f.profile, "authority.json"))
	dir := f.cleanHome(t)
	s, err = Check(f.root, false)
	must(t, err)
	if s != expected {
		t.Fatal("recovery check missed assets in a clean home")
	}
	absent(t, dir)
	c, err := config(f.root)
	must(t, err)
	if err = Activate(f.path, c, false); err == nil {
		t.Fatal("activation unexpectedly restored in read-only mode")
	}
	absent(t, dir)
	must(t, Activate(f.path, c, true))
	if os.Getenv("TALOSCONFIG") != filepath.Join(dir, "talosconfig") || os.Getenv("KUBECONFIG") != filepath.Join(dir, "kubeconfig") {
		t.Fatal("unexpected credential source")
	}
	_, err = observe.Credentials(c)
	must(t, err)
	for name, data := range sealed {
		path := filepath.Join(dir, name)
		if name == "talos-secrets.yaml" || name == "authority.json" {
			absent(t, path)
			continue
		}
		st, err := os.Lstat(path)
		must(t, err)
		if st.Mode() != 0600 || !bytes.Equal(load(t, path), data) {
			t.Fatal("recovered private file mismatch")
		}
	}
	copyBefore := capture(t, dir)
	s, err = Check(f.root, true)
	must(t, err)
	if s != expected {
		t.Fatal("repeated restoration changed status")
	}
	assertSame(t, copyBefore, dir)
	assertSame(t, before, f.root, f.profile)
}

func mustRel(t *testing.T, root, path string) string {
	t.Helper()
	r, err := filepath.Rel(root, path)
	must(t, err)
	return r
}

func TestRejectSignersBeforeBindingTrust(t *testing.T) {
	f := newFixture(t)
	before := capture(t, f.root, f.profile)
	if err := Seal(t.Context(), f.root, Options{Signers: bytes.NewReader(f.secrets)}); err == nil {
		t.Fatal("signers accepted without configured trust anchors")
	}
	assertSame(t, before, f.root, f.profile)
}

func TestActivateDraftDoesNotInstallCredentials(t *testing.T) {
	f := newFixture(t)
	dir := f.cleanHome(t)
	c, err := config(f.root)
	must(t, err)
	if err = Activate(f.path, c, true); err == nil {
		t.Fatal("activated a draft without platform access")
	}
	absent(t, dir)
}
