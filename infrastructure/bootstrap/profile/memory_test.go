package profile

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/theking90000/chomage/integrations/host"
)

func TestMemoryProfile(t *testing.T) {
	dirBase, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &Session{
		temp:   dirBase,
		public: map[string]string{"git-reader": "public reader", "git-bootstrap": "public publisher"},
		files: map[string][]byte{
			"git-reader":    []byte("reader payload"),
			"git-bootstrap": []byte("publisher payload"),
			"known_hosts":   []byte("host pin"),
			"kubeconfig":    []byte("kube payload"),
			"talosconfig":   []byte("talos payload"),
		},
	}
	defer s.Close()
	dir, err := s.memoryProfile(filepath.Join(s.temp, "publisher"), s.files)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 3 {
		t.Fatal("unexpected session files", err)
	}
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		b, err := os.ReadFile(path)
		want := s.public[entry.Name()] + "\n"
		if entry.Name() == "known_hosts" {
			want = "host pin"
		}
		if err != nil || string(b) != want {
			t.Fatal("unexpected disk projection", entry.Name())
		}
	}
	for name, want := range s.files {
		b, ok := host.Memory(filepath.Join(dir, name))
		if !ok || !bytes.Equal(b, want) {
			t.Fatal("missing session entry", name)
		}
		clear(b)
		if len(bytes.Trim(want, "\x00")) == 0 {
			t.Fatal("returned session storage")
		}
	}
	if b, ok := host.Memory(filepath.Join(dir, "git-writer")); !ok || b != nil {
		t.Fatal("unissued identity accepted")
	}
	s.Close()
	if _, ok := host.Memory(filepath.Join(dir, "git-reader")); ok {
		t.Fatal("closed session still registered")
	}
}
