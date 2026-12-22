package profile

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/theking90000/chomage/infrastructure/machines/observe"
)

func TestMemoryProfile(t *testing.T) {
	s := &Session{
		pair:   &observe.Profiles{Talos: []byte("talos payload"), Kubernetes: []byte("kube payload")},
		public: map[string]string{"git-reader": "public reader", "git-bootstrap": "public publisher"},
		files: map[string][]byte{
			"git-reader":    []byte("reader payload"),
			"git-bootstrap": []byte("publisher payload"),
			"known_hosts":   []byte("host pin"),
		},
	}
	defer s.Close()
	reader, err := s.Reader()
	if err != nil || reader.Bootstrap != nil {
		t.Fatal("expected only the reader", err)
	}
	publisher, err := s.Publisher()
	if err != nil || !bytes.Equal(publisher.Bootstrap, s.files["git-bootstrap"]) {
		t.Fatal("missing publisher", err)
	}
	for dir, count := range map[string]int{reader.Dir: 2, publisher.Dir: 3} {
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != count {
			t.Fatal("unexpected session files", err)
		}
		for _, entry := range entries {
			b, err := os.ReadFile(filepath.Join(dir, entry.Name()))
			want := s.public[strings.TrimSuffix(entry.Name(), ".pub")] + "\n"
			if entry.Name() == "known_hosts" {
				want = "host pin"
			}
			if err != nil || string(b) != want {
				t.Fatal("unexpected disk projection", entry.Name())
			}
		}
	}
	pair := s.Clients()
	s.Close()
	for _, raw := range [][]byte{pair.Talos, pair.Kubernetes, reader.Reader, publisher.Bootstrap} {
		if len(raw) == 0 || len(bytes.Trim(raw, "\x00")) != 0 {
			t.Fatal("session did not clear credential")
		}
	}
	if _, err := os.Stat(reader.Dir); !os.IsNotExist(err) {
		t.Fatal("temporary directory survived session")
	}
}
