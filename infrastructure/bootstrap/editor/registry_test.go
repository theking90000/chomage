package editor

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"strings"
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
	const pin = "other/handwritten.yaml"
	files[pin] = []byte(`# Keep this reviewed release
apiVersion: chomage.dev/v1
kind: Application
metadata: {name: chomage}
spec: {package: {registry: chomage, name: releases/chomage}, version: 1.0.0, digest: sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa}
`)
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
	if !bytes.Equal(result[pin], files[pin]) || len(result) != len(files) || !bytes.Contains(result[path], []byte(neighbor+"\n---\napiVersion: chomage.dev/v1\nkind: Key\n")) {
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

func TestRegistryWithoutSelection(t *testing.T) {
	c, s, source, _ := fixture(t)
	files, err := intent.ReadFiles(source.checkout.Directory())
	must(t, err)
	c.Registry = "mirror"
	must(t, files.Put("Cluster", c.Cluster.Name, "", c.ClusterResource()))
	must(t, files.Put("Registry", "mirror", "nested/r.yaml", intent.Registry{Repository: "mirror.example.org/team"}))
	c, err = files.Draft()
	must(t, err)
	var out bytes.Buffer
	ui := answers("", "")
	ui.Out = &out
	result, _, err := proposal(t.Context(), ui, files, c, s, "registry")
	must(t, err)
	if !maps.EqualFunc(result, files, bytes.Equal) || !strings.Contains(out.String(), "chomage create registry and select mirror") {
		t.Fatal("expected deferral with guidance and no edit")
	}
	result, next, err := proposal(t.Context(), answers("other", "registry.example.org/foo", ""), files, c, s, "registry")
	must(t, err)
	if next.Registry != "mirror" || !next.Registries["other"].Valid() || len(next.Applications) != 0 || !bytes.Equal(result["nested/r.yaml"], files["nested/r.yaml"]) {
		t.Fatal("unrelated registry changed platform selection")
	}
}
