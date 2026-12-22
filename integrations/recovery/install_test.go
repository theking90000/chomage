package recovery

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

const sentinel = "synthetic-public"

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func fakeFiles(tag string) map[string][]byte {
	return map[string][]byte{"known_hosts": []byte(sentinel + tag), "git-reader.pub": []byte(tag + sentinel)}
}

func assertFile(t *testing.T, name string, data []byte, mode os.FileMode) {
	t.Helper()
	st, err := os.Lstat(name)
	must(t, err)
	got, err := os.ReadFile(name)
	must(t, err)
	if st.Mode() != mode || !bytes.Equal(got, data) {
		t.Fatal("unexpected file data or mode")
	}
}

func TestInstallAndReplay(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, ".config", "chomage", "lab")
	files := fakeFiles("original")
	must(t, Install(path, files))
	for p := path; p != root; p = filepath.Dir(p) {
		st, err := os.Lstat(p)
		must(t, err)
		if st.Mode() != os.ModeDir|0700 {
			t.Fatal("expected a private directory")
		}
	}
	for name, data := range files {
		assertFile(t, filepath.Join(path, name), data, 0600)
	}
	grant := filepath.Join(path, "grants.json")
	must(t, os.WriteFile(grant, []byte("only local"), 0600))
	config := filepath.Join(path, "git-reader.pub")
	must(t, os.Chmod(config, 0400))
	before, err := os.Stat(config)
	must(t, err)
	must(t, Install(path, files))
	after, err := os.Stat(config)
	must(t, err)
	if !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("replay rewrote an existing file")
	}
	if err := Install(path, fakeFiles("replacement")); !errors.Is(err, errExisting) {
		t.Fatal("conflicting profile accepted")
	}
	assertFile(t, config, files["git-reader.pub"], 0400)
	assertFile(t, grant, []byte("only local"), 0600)
}

func TestRefuseUnsafeDestinations(t *testing.T) {
	root := t.TempDir()
	files := fakeFiles("original")
	for _, path := range []string{
		"", "/", "relative", "./profile", root + "/x/../y", root + "//profile",
		root + "/profile/", root + "/profile\x00", root + "/.",
	} {
		if err := Install(path, files); !errors.Is(err, errDestination) {
			t.Fatal("unsafe profile path accepted")
		}
	}
	for _, name := range []string{"../x", "git-reader", "git-bootstrap", "kubeconfig", "talosconfig"} {
		if err := Install(filepath.Join(root, "lab"), map[string][]byte{name: []byte(sentinel)}); !errors.Is(err, errFiles) {
			t.Fatal("unsafe credential path accepted", name)
		}
	}
	entries, err := os.ReadDir(root)
	must(t, err)
	if len(entries) != 0 {
		t.Fatal("unsafe input created a directory or credential")
	}
	unsafe := filepath.Join(root, "shared")
	must(t, os.Mkdir(unsafe, 0700))
	must(t, os.Chmod(unsafe, 0777))
	for _, dest := range []string{filepath.Join(unsafe, "lab"), filepath.Join(unsafe, "nested", "lab")} {
		if err := Install(dest, files); !errors.Is(err, errDestination) {
			t.Fatal("untrusted writable parent accepted")
		}
	}
	realParent := filepath.Join(root, "real")
	must(t, os.Mkdir(realParent, 0700))
	link := filepath.Join(root, "link")
	must(t, os.Symlink(realParent, link))
	if err := Install(filepath.Join(link, "lab"), files); !errors.Is(err, errDestination) {
		t.Fatal("symlinked parent accepted")
	}
	if err := Install(link, files); !errors.Is(err, errExisting) {
		t.Fatal("symlinked profile accepted")
	}
	entries, err = os.ReadDir(realParent)
	must(t, err)
	if len(entries) != 0 {
		t.Fatal("symlink target changed")
	}
}

func TestRefuseUnsafeExistingProfiles(t *testing.T) {
	files := fakeFiles("original")
	for _, variant := range []string{"empty", "partial", "directory-mode", "file-mode", "symlink", "hardlink", "fifo", "directory-as-file", "wrong-bytes"} {
		t.Run(variant, func(t *testing.T) {
			root := t.TempDir()
			profile := filepath.Join(root, "lab")
			must(t, os.Mkdir(profile, 0700))
			first, second := filepath.Join(profile, "known_hosts"), filepath.Join(profile, "git-reader.pub")
			if variant != "empty" {
				must(t, os.WriteFile(first, files["known_hosts"], 0600))
			}
			target := filepath.Join(root, "other")
			must(t, os.WriteFile(target, files["git-reader.pub"], 0600))
			switch variant {
			case "empty", "partial":
			case "symlink":
				must(t, os.Symlink(target, second))
			case "hardlink":
				must(t, os.Link(target, second))
			case "fifo":
				must(t, unix.Mkfifo(second, 0600))
			case "directory-as-file":
				must(t, os.Mkdir(second, 0700))
			case "directory-mode":
				must(t, os.WriteFile(second, files["git-reader.pub"], 0600))
				must(t, os.Chmod(profile, 0755))
			case "file-mode":
				must(t, os.WriteFile(second, files["git-reader.pub"], 0600))
				must(t, os.Chmod(second, 0644))
			case "wrong-bytes":
				must(t, os.WriteFile(second, bytes.Repeat([]byte{'x'}, len(files["git-reader.pub"])), 0600))
			}
			if err := Install(profile, files); !errors.Is(err, errExisting) {
				t.Fatal("unsafe or partial profile was accepted")
			}
			assertFile(t, target, files["git-reader.pub"], 0600)
			if variant != "empty" {
				assertFile(t, first, files["known_hosts"], 0600)
			}
			if variant == "empty" || variant == "partial" {
				if _, err := os.Lstat(second); !os.IsNotExist(err) {
					t.Fatal("partial profile was modified")
				}
			}
		})
	}
}

func TestConcurrentInstallPublishesOneCompleteProfile(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "lab")
	abandoned := filepath.Join(root, ".recovery-failed")
	must(t, os.Mkdir(abandoned, 0700))
	must(t, os.WriteFile(filepath.Join(abandoned, "known_hosts"), []byte("old"), 0600))
	const attempts = 16
	files := []map[string][]byte{fakeFiles("blue"), fakeFiles("green")}
	type result struct {
		index int
		err   error
	}
	start := make(chan struct{})
	done := make(chan result, attempts)
	for i := range attempts {
		go func() {
			<-start
			done <- result{i % 2, Install(dir, files[i%2])}
		}()
	}
	close(start)
	results := make([]result, attempts)
	for i := range results {
		results[i] = <-done
	}
	winner := -1
	for _, r := range results {
		if r.err == nil {
			winner = r.index
			break
		}
	}
	if winner < 0 {
		t.Fatalf("no profile installed, first error %v", results[0].err)
	}
	for _, r := range results {
		if (winner == r.index && r.err != nil) || (winner != r.index && !errors.Is(r.err, errExisting)) {
			t.Fatal("concurrent recovery returned inconsistent results")
		}
	}
	for name, data := range files[winner] {
		assertFile(t, filepath.Join(dir, name), data, 0600)
	}
	assertFile(t, filepath.Join(abandoned, "known_hosts"), []byte("old"), 0600)
	entries, err := os.ReadDir(root)
	must(t, err)
	if len(entries) != 2 {
		t.Fatal("staging files left behind after concurrent recovery")
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".recovery-") && e.Name() != filepath.Base(abandoned) {
			t.Fatal("lost staging credentials")
		}
	}
}
