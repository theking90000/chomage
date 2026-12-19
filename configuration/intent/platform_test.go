package intent

import (
	"bytes"
	"strings"
	"testing"
)

func TestOptionalPlatform(t *testing.T) {
	c, _ := splitFixture(t)
	c.Charts = ""
	c.Registry = "mirror"
	const prefix = "mirror.example.org/team/product"
	c.Registries = map[string]Registry{"mirror": {Repository: prefix}}
	files, err := Split(c)
	if err != nil {
		t.Fatal(err)
	}
	c, err = files.Draft()
	if err != nil || c.DeliveryPrerequisites() == nil {
		t.Fatal("expected valid inventory awaiting a release", err)
	}
	registry := files["registry-mirror.yaml"]
	files["registry-mirror.yaml"] = append(bytes.Clone(registry), []byte("  credential: missing\n")...)
	if _, err = files.Draft(); err == nil {
		t.Fatal("accepted missing registry key")
	}
	files["registry-mirror.yaml"] = registry
	stream := "nested/custom.yaml"
	files[stream] = files[RootFile]
	delete(files, RootFile)
	app := Application{Package: PlatformName, Version: "123.4.5", Digest: "sha256:" + strings.Repeat("f", 64)}
	path, err := files.Declare("Application", PlatformName, app)
	if err != nil || path != stream {
		t.Fatal("expected the Cluster stream", err)
	}
	c, err = files.Draft()
	if err != nil || c.PlatformRef() != prefix+"/releases/chomage@"+app.Digest {
		t.Fatal("wrong platform reference", err)
	}
	original := files[stream]
	for _, bad := range [][2]string{{app.Digest, "latest"}, {app.Version, "edge"}, {"package: chomage", "package: other"}} {
		files[stream] = bytes.Replace(original, []byte(bad[0]), []byte(bad[1]), 1)
		if _, err = files.Draft(); err == nil {
			t.Error("accepted invalid platform", bad)
		}
	}
	files[stream] = original
	files["duplicate.yaml"], err = Encode(NewResource("Application", PlatformName, app))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = files.Draft(); err == nil {
		t.Fatal("accepted duplicate pin")
	}
}
