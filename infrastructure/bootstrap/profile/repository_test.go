package profile

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
)

func TestRepositoryWriterCustody(t *testing.T) {
	f := newFixture(t)
	f.bound = bytes.Replace(f.bound, []byte("  repository:"), []byte("  charts: oci://charts.example.org/project\n  repository:"), 1)
	f.bound = append(f.bound, []byte(`---
apiVersion: chomage.dev/v1
kind: RepositoryApplication
metadata: {name: console}
spec:
  package: private-console
  version: 1.0.0
  access: read
  chartDigest: sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc
  values:
    image:
      repository: registry.example.org/project/console
      digest: sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd
`)...)
	f.seal(t)
	must(t, Seal(t.Context(), f.root, Options{GenerateWriter: "git-writer"}))
	c, err := config(f.root)
	must(t, err)
	refuse := func(s *Session, c intent.Config) {
		t.Helper()
		if key, err := s.RepositoryWriter(c); err == nil || key != nil {
			t.Fatal("returned an unverified repository writer")
		}
	}
	publisher, err := OpenRuntime(t.Context(), f.root, c, nil)
	must(t, err)
	if !publisher.HasPublisher() {
		t.Fatal("expected bootstrap publisher")
	}
	c.Applications["console"].Repository.Access = "write"
	refuse(nil, c)
	refuse(publisher, c)
	publisher.Close()

	must(t, Seal(t.Context(), f.root, Options{GenerateWriter: "dashboard-writer"}))
	store(t, f.path, bytes.Replace(f.bound, []byte("access: read"), []byte("access: write"), 1))
	home := f.cleanHome(t)
	before := capture(t, f.root, f.profile)
	s, err := OpenRuntime(t.Context(), f.root, c, nil)
	must(t, err)
	defer s.Close()
	key, err := s.RepositoryWriter(c)
	must(t, err)
	if !matchSSH(key, s.files["dashboard-writer.pub"]) || bytes.Equal(key, s.files["git-writer"]) ||
		bytes.Equal(key, s.files["flux"]) || bytes.Equal(key, s.files["ssh"]) {
		t.Fatal("wrong Git role")
	}
	clear(key)
	must(t, s.Verify(f.root, c)) // The caller clears only its copy.
	for _, mode := range []string{"read", "none"} {
		noWrite := c
		noWrite.Applications = nil
		if mode == "read" {
			app := c.Applications["console"]
			app.Repository = &intent.RepositoryGrant{Access: "read", ChartDigest: app.Repository.ChartDigest}
			noWrite.Applications = map[string]intent.Application{"console": app}
		}
		if key, err := s.RepositoryWriter(noWrite); err != nil || key != nil {
			t.Fatal("read-only access selected a writer")
		}
	}
	other := c
	remote := *c.GitOps
	remote.Repository = "ssh://git@github.com/synthetic/other.git"
	other.GitOps = &remote
	refuse(s, other)
	other = c
	other.Cluster.Trust.SystemUID = "12345678-2222-3333-4444-123456789012"
	refuse(s, other)
	other = c
	other.Cluster.Trust = intent.Trust{}
	refuse(s, other)
	other = c
	other.Charts = "https://example.org/charts"
	refuse(s, other)
	dir, err := s.Runtime()
	must(t, err)
	absent(t, filepath.Join(dir, "dashboard-writer"))
	absent(t, filepath.Join(dir, "git-writer"))
	s.Close()
	refuse(s, c)
	absent(t, dir)
	absent(t, home)
	assertSame(t, before, f.root, f.profile)

	// Even an authenticated envelope cannot reuse the publisher as a second role.
	f.replaceArchive(t, func(files map[string][]byte) {
		files["dashboard-writer"] = files["git-writer"]
		files["dashboard-writer.pub"] = files["git-writer.pub"]
	})
	if invalid, err := OpenRuntime(t.Context(), f.root, c, nil); err == nil || invalid != nil {
		t.Fatal("accepted a writer sharing the publisher identity")
	}
}
