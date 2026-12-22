package instance

import (
	"bytes"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/distribution"
)

func TestOptionalPlatform(t *testing.T) {
	c, _ := splitFixture(t)
	const prefix = "mirror.example.org/team/product"
	c.Registries["mirror"] = coreapi.Registry{Repository: prefix}
	files, err := Split(c)
	if err != nil {
		t.Fatal(err)
	}
	c, err = Draft(files)
	if err != nil || c.DeliveryPrerequisites() == nil {
		t.Fatal("expected valid inventory awaiting a release", err)
	}
	registry := files["registry-mirror.yaml"]
	files["registry-mirror.yaml"] = append(bytes.Clone(registry), []byte("  credential: missing\n")...)
	if _, err = Draft(files); err == nil {
		t.Fatal("accepted missing registry key")
	}
	files["registry-mirror.yaml"] = registry
	stream := "nested/custom.yaml"
	files[stream] = files[RootFile]
	delete(files, RootFile)
	app := coreapi.Application{Package: coreapi.Package{Registry: "mirror", Name: "releases/chomage"}, Version: "123.4.5", Digest: "sha256:" + strings.Repeat("f", 64)}
	path, err := Declare(files, "Application", coreapi.PlatformName, app)
	if err != nil || path != stream {
		t.Fatal("expected the Cluster stream", err)
	}
	c, err = Draft(files)
	if err != nil || c.PlatformRef() != prefix+"/releases/chomage@"+app.Digest {
		t.Fatal("wrong platform reference", err)
	}
	original := files[stream]
	for _, bad := range [][2]string{{app.Digest, "latest"}, {app.Version, "edge"}, {"registry: mirror", "registry: missing"}} {
		files[stream] = bytes.Replace(original, []byte(bad[0]), []byte(bad[1]), 1)
		if _, err = Draft(files); err == nil {
			t.Error("accepted invalid platform", bad)
		}
	}
	files[stream] = original
	files["duplicate.yaml"], err = resources.Encode(distribution.NewResource("Application", coreapi.PlatformName, app))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Draft(files); err == nil {
		t.Fatal("accepted duplicate pin")
	}
}

func TestExplicitPackageLocation(t *testing.T) {
	c, _ := splitFixture(t)
	c.Registries["mirror"] = coreapi.Registry{Repository: "registry.example.org/other"}
	pin := coreapi.Application{Package: coreapi.Package{Registry: "mirror", Name: "custom/production/stack"}, Version: "3.1.0", Digest: "sha256:" + strings.Repeat("a", 64)}
	c.Applications[coreapi.PlatformName] = pin
	files, err := Split(c)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Compile(files)
	if err != nil || got.PlatformRef() != "registry.example.org/other/custom/production/stack@"+pin.Digest {
		t.Fatal("package location was inferred from the Cluster or application name", err)
	}
	if path, ok := got.PackagePath(coreapi.Package{Registry: "packages", Name: "releases/chomage"}); !ok || path != "registry.example.org/project/releases/chomage" {
		t.Fatal("registry prefix ignored", path)
	}
	roundTrip, err := Split(got)
	if err != nil {
		t.Fatal(err)
	}
	withPackage, err := Compile(roundTrip)
	if err != nil || withPackage.PlatformRef() != got.PlatformRef() {
		t.Fatal("package location changed during round trip", err)
	}
	for _, name := range []string{"", "/charts/foo", "a//b", "a/../b", "a/", "oci://elsewhere.test/chart", "a@sha256:abc", "foo:1.0.0", "a?q", "a%2fb"} {
		if _, ok := got.PackagePath(coreapi.Package{Registry: "packages", Name: name}); ok {
			t.Errorf("accepted invalid package path %q", name)
		}
	}
	if _, ok := got.PackagePath(coreapi.Package{Registry: "missing", Name: "charts/foo"}); ok {
		t.Fatal("accepted an undeclared registry")
	}
}
