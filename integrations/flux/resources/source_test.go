package resources

import (
	"archive/tar"
	"compress/gzip"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Use the Flux artifact builder, not filepath.Match. In Flux, a positive
// match on a parent component also applies to every file below that parent.
func TestSourceIncludesOnlyInstanceYAML(t *testing.T) {
	if _, err := exec.LookPath("flux"); err != nil {
		t.Skip("flux CLI unavailable")
	}
	tmp := t.TempDir()
	root := filepath.Join(tmp, "checkout")
	bundle := filepath.Join(tmp, "source.tgz")
	want := []string{"cluster.yaml", "my apps/é #2, group.yaml", "my apps/a/b/nested.yaml", "archive.v1/console.yaml"}
	paths := slices.Clone(want)
	for _, dir := range []string{"", "my apps/", "my apps/a/b/"} {
		for _, name := range []string{"README.md", "other.yml", "data.json", ".private.yaml", ".git/config", ".hidden/sub/item.yaml", "kustomization.yml", "Kustomization", "kustomization.yaml", "Kustomization.yaml", "old.yaml/unexpected.json", "old.yaml/bad.yml", "module.yaml/x/bad.txt", "module.yaml/x/Kustomization"} {
			paths = append(paths, dir+name)
		}
	}
	for _, path := range paths {
		file := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("fixture\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	args := []string{"build", "artifact", "--path", root, "--output", bundle, "--ignore-paths", strings.ReplaceAll(strings.TrimSpace(ignore), "\n", ",")}
	cmd := exec.CommandContext(t.Context(), "flux", args...)
	cmd.Env = []string{"HOME=" + tmp, "KUBECONFIG=" + os.DevNull, "PATH=" + os.Getenv("PATH"), "LC_ALL=C"}
	if out, e := cmd.CombinedOutput(); e != nil {
		t.Fatal(e, string(out))
	}
	file, err := os.Open(bundle)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	var got []string
	for {
		entry, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if entry.Typeflag == tar.TypeReg {
			got = append(got, entry.Name)
		}
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("Flux archive paths %q, want %q", got, want)
	}
}
