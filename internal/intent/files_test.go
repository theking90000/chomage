package intent

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func splitFixture(t *testing.T) (Config, Files) {
	t.Helper()
	c, err := Load("../../examples/chomage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	c.GitOps = &GitOps{Repository: "ssh://git@git.example.org/group/instance.git", Branch: "generated/applications", SyncNamespace: "sync", WorkloadNamespace: "applications"}
	m := c.Machines["beacon"]
	m.Hostname = "node-one"
	c.Machines["beacon"] = m
	c.Services = map[string]Service{"welcome": {Kind: "http", Machine: "beacon", Message: "First"}}
	c.RetireServices = []string{"previous"}
	f, err := Split(c)
	if err != nil {
		t.Fatal(err)
	}
	return c, f
}
func fixtureDir(t *testing.T, files Files) string {
	t.Helper()
	dir := t.TempDir()
	for path, b := range files {
		filename := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filename, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}
func TestResourceRoundTrip(t *testing.T) {
	c, f := splitFixture(t)
	d := fixtureDir(t, f)
	got, err := Load(filepath.Join(d, RootFile))
	if err != nil {
		t.Fatal(err)
	}
	c.Layout = "files"
	if !reflect.DeepEqual(got, c) {
		t.Fatal("split changed intent")
	}
	if len(f) != 4 {
		t.Fatal(f.Names())
	}
	if bytes.Contains(f[RootFile], []byte("beacon")) || bytes.Contains(f[RootFile], []byte("welcome")) {
		t.Fatal("duplicated inventory")
	}
}
func TestResourceRejections(t *testing.T) {
	m := "resources/machines/beacon.yaml"
	s := "resources/services/welcome.yaml"
	for name, edit := range map[string]func(Files){
		"empty-machine": func(f Files) { f[m] = nil },
		"wrong-kind":    func(f Files) { f[m] = bytes.Replace(f[m], []byte("Machine"), []byte("Service"), 1) },
		"name-mismatch": func(f Files) { f[m] = bytes.Replace(f[m], []byte("beacon"), []byte("other"), 1) },
		"unknown":       func(f Files) { f[s] = append(f[s], []byte("  mistyped: UNPRINTABLE\n")...) },
		"second-doc":    func(f Files) { f[m] = append(f[m], []byte("---\nfoo: bar\n")...) },
		"extra":         func(f Files) { f["resources/services/welcome.yml"] = f[s] },
		"escape":        func(f Files) { f["resources/services/../../evil.yaml"] = f[s] },
		"mixed":         func(f Files) { f[RootFile] = append(f[RootFile], []byte("machines: {}\n")...) },
		"unset":         func(f Files) { delete(f, m) },
		"service-ref":   func(f Files) { f[s] = bytes.Replace(f[s], []byte("beacon"), []byte("unknown"), 1) },
		"no-gitops":     func(f Files) { f[RootFile] = bytes.Split(f[RootFile], []byte("gitops:"))[0] },
	} {
		t.Run(name, func(t *testing.T) {
			_, f := splitFixture(t)
			edit(f)
			if c, err := f.Compile(); err == nil || len(c.Machines) != 0 || strings.Contains(err.Error(), "UNPRINTABLE") {
				t.Fatal("partial or unsafe config accepted")
			}
		})
	}
}
func TestFilesystemEntries(t *testing.T) {
	_, f := splitFixture(t)
	d := fixtureDir(t, f)
	root := filepath.Join(d, RootFile)
	if err := os.Symlink(root, filepath.Join(d, "resources", "services", "alias.yaml")); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(root); err == nil {
		t.Fatal("resource symlink allowed")
	}
	d = fixtureDir(t, f)
	root = filepath.Join(d, RootFile)
	if err := os.Rename(filepath.Join(d, "resources", "services"), filepath.Join(d, "missing")); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(root); err == nil {
		t.Fatal("missing service directory silently removed services")
	}
}
func TestDraftCannotOperate(t *testing.T) {
	files := Files{RootFile: []byte("schema: chomage/v1\nlayout: files\ncluster: {name: example, talos: v1.14.8, kubernetes: v1.37.1, flux: v2.10.2}\n")}
	c, err := files.Draft()
	if err != nil {
		t.Fatal(err)
	}
	if c.Validate() == nil {
		t.Fatal("draft is live")
	}
	if _, err = files.Compile(); err == nil {
		t.Fatal("draft passed live validation")
	}
}

func TestMigrateAndRerun(t *testing.T) {
	b, err := os.ReadFile("../../examples/chomage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	dir := fixtureDir(t, Files{RootFile: b})
	if err = Migrate(dir); err != nil {
		t.Fatal(err)
	}
	if err = Migrate(dir); err != nil {
		t.Fatal(err)
	}
	c, err := Load(filepath.Join(dir, RootFile))
	if err != nil || c.Layout != "files" || len(c.Machines) != 1 {
		t.Fatal("failed migration", err)
	}
	dir = fixtureDir(t, Files{RootFile: b, "resources/machines/beacon.yaml": []byte("foreign")})
	if Migrate(dir) == nil {
		t.Fatal("overwritten conflicting resource")
	}
	if original, err := os.ReadFile(filepath.Join(dir, RootFile)); err != nil || !bytes.Equal(original, b) {
		t.Fatal("lost original root")
	}
}
