package profile

import (
	"bytes"
	"crypto/rand"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
)

func TestKeysCanShareAnyResourceStream(t *testing.T) {
	for _, position := range []string{"first", "middle", "last"} {
		t.Run(position, func(t *testing.T) {
			f := newFixture(t)
			f.seal(t)
			ring := load(t, f.keyringPath(t))
			cluster, machine, ok := bytes.Cut(f.bound, []byte("---\n"))
			if !ok {
				t.Fatal("missing neighboring resources")
			}
			prefix, suffix := []byte{}, []byte{}
			switch position {
			case "first":
				suffix = slices.Concat([]byte("---\n"), f.bound)
			case "middle":
				prefix = slices.Concat(cluster, []byte("---\n"))
				suffix = slices.Concat([]byte("---\n"), machine)
			case "last":
				prefix = slices.Concat(f.bound, []byte("---\n"))
			}
			// A checkout with only one non-standard, nested YAML file
			// must behave like independent files.
			f.root = t.TempDir()
			path := filepath.Join(f.root, "inventory", "arbitrary.yaml")
			must(t, os.MkdirAll(filepath.Dir(path), 0700))
			store(t, path, slices.Concat(prefix, ring, suffix))
			must(t, Seal(t.Context(), f.root, Options{GenerateWriter: "dashboard-writer"}))
			body := load(t, path)
			if f.keyringPath(t) != path || !bytes.HasPrefix(body, prefix) || !bytes.HasSuffix(body, suffix) || bytes.Contains(body, ring) {
				t.Fatal("Updating keys changed an adjacent document or moved the resource")
			}
			absent(t, filepath.Join(f.root, intent.KeysFile))
			f.cleanHome(t)
			summary, err := Check(f.root, false)
			must(t, err)
			if !summary.Dashboard || !summary.Platform || !summary.Signers {
				t.Fatal("lost credentials in a shared stream")
			}
		})
	}
}

func TestPasswordSessionDoesNotRequireLocalProfile(t *testing.T) {
	if testing.Short() {
		t.Skip("full-cost passphrase derivations")
	}
	f := newFixture(t)
	// Deliberately leave a same-name cluster on the original workstation.
	// The password workflow must not reuse it, even as a source of keys.
	before := capture(t, f.profile, f.offline)
	root := t.TempDir()
	store(t, filepath.Join(root, "unrelated.yaml"), f.draft)
	c, err := config(root)
	must(t, err)
	secret := rand.Text()
	supplyPassword(t, secret)
	s, ring, err := New(t.Context(), root, c, "passphrase", InitialKeys{Dashboard: true, Publisher: true})
	must(t, err)
	defer s.Close()
	if !s.HasPublisher() || ring["talos-ca"].Encrypted == "" || ring["kubernetes-ca"].Encrypted == "" || bytes.Equal(s.files["ssh"], load(t, filepath.Join(f.profile, "ssh"))) {
		t.Fatal("wrong role set or reused local private material")
	}
	docs := intent.Files{}
	must(t, docs.PutKeys(ring))
	raw := docs[intent.KeysFile]
	store(t, filepath.Join(root, "custody.yaml"), raw)
	var hint bytes.Buffer
	s.Hint(&hint, "passphrase")
	for role := range roleKeys {
		pub := ring[role].PublicKey
		if pub == "" {
			t.Fatal("missing SSH role")
		}
		if !bytes.Contains(hint.Bytes(), []byte(pub)) {
			t.Fatal("missing enrollment key")
		}
	}
	for _, name := range []string{"ssh", "dashboard-writer", "git-writer", "flux", "sops.agekey"} {
		if bytes.Contains(raw, s.files[name]) || bytes.Contains(hint.Bytes(), s.files[name]) {
			t.Fatal("public output includes private material")
		}
	}
	if bytes.Contains(raw, []byte(secret)) || bytes.Contains(hint.Bytes(), []byte(secret)) {
		t.Fatal("passphrase exposed")
	}
	assertSame(t, before, f.profile, f.offline)
	newHome := t.TempDir()
	t.Setenv("HOME", newHome)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(newHome, "never-created"))
	t.Setenv("CHOMAGE_RECOVERY_IDENTITY", "")
	t.Setenv("TALOSCONFIG", "")
	t.Setenv("KUBECONFIG", "")
	untouched := capture(t, root, newHome)
	c, err = config(root)
	must(t, err)
	supplyPassword(t, secret)
	opened, err := Open(root, c)
	must(t, err)
	defer opened.Close()
	if !opened.HasPublisher() || !maps.EqualFunc(s.files, opened.files, bytes.Equal) {
		t.Fatal("new workstation did not recover identical capabilities")
	}
	assertSame(t, untouched, root, newHome)
}

func TestSessionProjectsOnlyClientCredentials(t *testing.T) {
	f := newFixture(t)
	f.seal(t)
	for _, role := range []string{"git-writer", "dashboard-writer"} {
		must(t, Seal(t.Context(), f.root, Options{GenerateWriter: role}))
	}
	local := f.cleanHome(t)
	c, err := config(f.root)
	must(t, err)
	s, err := Open(f.root, c)
	must(t, err)
	defer s.Close()
	captured := maps.Clone(s.files)
	dir, err := s.Runtime()
	must(t, err)
	entries, err := os.ReadDir(dir)
	must(t, err)
	allowed := []string{"flux", "git-writer", "known_hosts", "kubeconfig", "talosconfig"}
	if len(entries) != len(allowed) {
		t.Fatal("unexpected number of projected credentials")
	}
	for _, entry := range entries {
		st, err := entry.Info()
		must(t, err)
		if !slices.Contains(allowed, entry.Name()) || st.Mode() != 0600 || !bytes.Equal(load(t, filepath.Join(dir, entry.Name())), s.files[entry.Name()]) {
			t.Fatal("unexpected file or unsafe temporary projection")
		}
	}
	before := capture(t, dir)
	again, err := s.Runtime()
	must(t, err)
	if again != dir {
		t.Fatal("runtime created a second profile")
	}
	assertSame(t, before, dir)
	absent(t, local)
	s.Close()
	absent(t, filepath.Dir(dir))
	if _, err := s.Runtime(); err == nil || s.HasPublisher() {
		t.Fatal("closed session still usable")
	}
	for _, data := range captured {
		if !bytes.Equal(data, make([]byte, len(data))) {
			t.Fatal("session retained private byte buffers after close")
		}
	}
}
