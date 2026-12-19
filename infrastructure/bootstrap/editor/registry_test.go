package editor

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
)

func TestGHCRSetup(t *testing.T) {
	c, s, source, _ := fixture(t)
	files, err := intent.ReadFiles(source.checkout.Directory())
	must(t, err)
	c.Registry = "chomage"
	must(t, files.Put("Cluster", c.Cluster.Name, "", c.ClusterResource()))
	const path = "custom/packages.yaml"
	must(t, files.Put("Registry", "chomage", path, intent.Registry{Repository: intent.DefaultRegistry}))
	const neighbor = `---
# Keep this document intact
apiVersion: chomage.dev/v1
kind: Network
metadata: {name: extra}
spec: {subnet: 10.77.0.0/24}`
	files[path] = append(files[path], neighbor...)
	c, err = files.Draft()
	must(t, err)
	dir := t.TempDir()
	script := `#!/bin/sh
set -eu
case "$*" in
 "api --hostname github.com --include user")
 printf 'HTTP/2.0 200 OK\r\nX-OAuth-Scopes: read:packages\r\n\r\n{"login":"alice"}' ;;
 "auth token --hostname github.com") echo ghp_synthetic ;;
 *) exit 1 ;;
esac`
	must(t, os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0700))
	t.Setenv("PATH", dir)
	ui := answers("", "y")
	var out bytes.Buffer
	ui.Out = &out
	result, next, err := proposal(t.Context(), ui, files, c, s, "registry")
	must(t, err)
	ring, err := result.Keys()
	must(t, err)
	if next.PullRegistry().Credential != "chomage-pull" || ring["chomage-pull"].Type != "registry" || c.PullRegistry().Credential != "" {
		t.Fatal("missing encrypted registry attachment")
	}
	if len(result) != len(files) || !bytes.Contains(result[path], []byte(neighbor+"\n---\napiVersion: chomage.dev/v1\nkind: Key\n")) {
		t.Fatal("expected the Key appended after the existing documents in the Registry file")
	}
	for _, data := range [][]byte{out.Bytes(), result[path]} {
		if bytes.Contains(data, []byte("ghp_synthetic")) {
			t.Fatal("leaked credential")
		}
	}
	for _, host := range []string{"ghcr.io", "ghcr.io.example"} {
		inputs := []string{""}
		if host == "ghcr.io" {
			inputs = []string{"n", ""}
		}
		user, token, err := (form{answers(inputs...)}).registryLogin(t.Context(), host)
		if err != nil || user != "" || token != nil {
			t.Fatal("anonymous access failed")
		}
	}
}
