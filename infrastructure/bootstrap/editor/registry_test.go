package editor

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/updater/api"
	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/distribution"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
)

func TestInitialReleasePolicy(t *testing.T) {
	c := instance.Config{Cluster: instance.Cluster{Name: "home", Talos: "v1.14.8", Kubernetes: "v1.37.1", Flux: "v2.10.2"},
		GitOps: &coreapi.GitOps{Repository: "ssh://git@git.example.org/group/instance.git", Branch: "main"}}
	const path = "nested/cluster.yaml"
	cluster, err := resources.Encode(distribution.NewResource("Cluster", c.Cluster.Name, c.ClusterResource()))
	must(t, err)
	files := resources.Files{path: cluster}
	must(t, instance.Put(files, "Registry", "packages", "packages.yaml", coreapi.Registry{Repository: distribution.DefaultRegistry}))
	app := coreapi.Application{Package: coreapi.Package{Registry: "packages", Name: "releases/chomage"}, Version: "6.0.0", Digest: "sha256:" + strings.Repeat("a", 64)}
	for _, test := range []struct {
		input []string
		mode  string
		track updaterapi.UpdateTrack
	}{
		{[]string{""}, "", updaterapi.UpdateTrack{}},
		{[]string{"yes", "patch", "", ""}, "Notify", updaterapi.UpdateTrack{Semver: "patch"}},
		{[]string{"y", "", "main", "", "Automatic", "", ""}, "Automatic", updaterapi.UpdateTrack{Tag: "main"}},
	} {
		next := maps.Clone(files)
		ui := answers(test.input...)
		var out bytes.Buffer
		ui.Out = &out
		must(t, (form{ui}).initialRelease(t.Context(), next, c, app))
		got, err := instance.Draft(next)
		must(t, err)
		if got.Applications["chomage"].Digest != app.Digest || got.Cluster.Operator.SelfUpdate || bytes.Contains(next[path], []byte("allowPlatformUpdate:")) ||
			len(next) != len(files) || !bytes.HasPrefix(next[path], files[path]) || strings.Contains(out.String(), "Create an UpdatePolicy") != distribution.Includes("updater") {
			t.Fatal("expected a platform pin with unchanged grants in the original stream")
		}
		if test.mode == "" {
			if len(got.UpdatePolicies) != 0 {
				t.Fatal("default answer must leave updates disabled")
			}
			if !distribution.Includes("updater") {
				return
			}
			continue
		}
		p := got.UpdatePolicies["chomage"]
		if !slices.Equal(p.Applications, []string{"chomage"}) || p.Track != test.track || p.Mode != test.mode || p.Interval != "12h" {
			t.Fatalf("unexpected platform policy %+v", p)
		}
		if strings.Contains(out.String(), "UpdatePolicy.spec.allowPlatformUpdate") != (test.mode == "Automatic") {
			t.Fatal("expected a publication prompt only for automatic platform updates")
		}
	}

	// A single review may enable both grants alongside the first pin.
	// Interrupting the second decision must discard all three edits.
	for _, test := range []struct {
		publish, deploy string
	}{
		{"y", ""},
		{"y", "yes"},
		{"y", "no"},
		{"n", "yes"},
	} {
		input := []string{"y", "patch", "", "Automatic", test.publish}
		if test.deploy != "" {
			input = append(input, test.deploy)
		}
		ui := answers(input...)
		var out bytes.Buffer
		ui.Out = &out
		next, got, err := instance.Transact(files, func(draft resources.Files) error {
			return (form{ui}).initialRelease(t.Context(), draft, c, app)
		})
		if !bytes.Equal(files[path], cluster) {
			t.Fatal("modified original Cluster before review")
		}
		if test.deploy == "" {
			if err == nil || next != nil {
				t.Fatal("interruption retained a partial grant")
			}
			continue
		}
		must(t, err)
		p := got.UpdatePolicies["chomage"]
		if p.AllowPlatformUpdate != (test.publish == "y") || got.Cluster.Operator.SelfUpdate != (test.deploy == "yes") || p.Mode != "Automatic" ||
			got.Applications["chomage"].Digest != app.Digest || len(next) != len(files) || !strings.Contains(out.String(), "run chomage to apply") {
			t.Fatal("expected independent grants, pin and policy in one proposal", test)
		}
	}
}

func TestExistingPlatformDelegation(t *testing.T) {
	if !distribution.Includes("updater") {
		if strings.Contains(strings.ToLower(createUsage()), "updatepolicy") {
			t.Fatal("advertised a missing updater")
		}
		return
	}
	const path = "nested/cluster.yaml"
	files := resources.Files{path: []byte(`apiVersion: chomage.dev/v1
kind: Cluster
metadata: {name: home}
spec:
  repository: ssh://git@git.example.org/group/instance.git
  talos: v1.14.8
  kubernetes: v1.37.1
  flux: v2.10.2
  operator: {selfUpdate: true} # preserve this note
`)}
	must(t, instance.Put(files, "Registry", "packages", "packages.yaml", coreapi.Registry{Repository: distribution.DefaultRegistry}))
	_, err := instance.StageDeclaration(files, distribution.ID("Application", "chomage"), coreapi.Application{
		Package: coreapi.Package{Registry: "packages", Name: "releases/chomage"}, Version: "6.0.0", Digest: "sha256:" + strings.Repeat("a", 64),
	})
	must(t, err)
	c, err := instance.Draft(files)
	must(t, err)
	for _, answer := range []string{"y", "n"} {
		ui := answers("weekly", "", "patch", "", "Automatic", answer)
		var out bytes.Buffer
		ui.Out = &out
		next, got, err := instance.Transact(files, func(draft resources.Files) error {
			return (form{ui}).declare(t.Context(), draft, c, nil, "updatepolicy")
		})
		must(t, err)
		if strings.Contains(out.String(), "operator.selfUpdate") || !got.Cluster.Operator.SelfUpdate ||
			got.UpdatePolicies["weekly"].AllowPlatformUpdate != (answer == "y") || !bytes.HasPrefix(next[path], files[path]) {
			t.Fatal("expected an independent choice for the missing updater grant")
		}
	}
}

func TestGHCRSetup(t *testing.T) {
	c, s, source, _ := fixture(t)
	files, err := resources.ReadFiles(source.checkout.Directory())
	must(t, err)
	const path = "custom/packages.yaml"
	must(t, instance.Put(files, "Registry", "chomage", path, coreapi.Registry{Repository: distribution.DefaultRegistry}))
	const neighbor = `---
# Keep this document intact
apiVersion: networking.chomage.dev/v1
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
	c, err = instance.Draft(files)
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
	ring, err := instance.Keys(result)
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
	// An unpinned instance can save a private registry without discovering a release.
	delete(files, pin)
	c, err = instance.Draft(files)
	must(t, err)
	ui = answers("", "y", "n")
	ui.Out = &out
	_, next, err = proposal(t.Context(), ui, files, c, s, "registry")
	must(t, err)
	if next.Registries["chomage"].Credential == "" || len(next.Applications) != 0 || !strings.Contains(out.String(), "Look for the first Chomage release") {
		t.Fatal("declining discovery must preserve the credential edit alone")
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
	files, err := resources.ReadFiles(source.checkout.Directory())
	must(t, err)
	must(t, instance.Put(files, "Registry", "mirror", "nested/r.yaml", coreapi.Registry{Repository: "mirror.example.org/team"}))
	c, err = instance.Draft(files)
	must(t, err)
	var out bytes.Buffer
	ui := answers("", "")
	ui.Out = &out
	result, _, err := proposal(t.Context(), ui, files, c, s, "registry")
	must(t, err)
	if !maps.EqualFunc(result, files, bytes.Equal) || !strings.Contains(out.String(), "chomage create registry") {
		t.Fatal("expected deferral with guidance and no edit")
	}
	result, next, err := proposal(t.Context(), answers("other", "registry.example.org/foo", ""), files, c, s, "registry")
	must(t, err)
	if !next.Registries["other"].Valid() || len(next.Applications) != 0 || !bytes.Equal(result["nested/r.yaml"], files["nested/r.yaml"]) {
		t.Fatal("unrelated registry changed platform selection")
	}
}
