package release

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/distribution"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
)

// Reproduce a release from this tree, including a previous candidate
// published under the same version but without the access controller.
func platformBundle(t *testing.T, omit string) []byte {
	t.Helper()
	var layer bytes.Buffer
	gz := gzip.NewWriter(&layer)
	tw := tar.NewWriter(gz)
	add := func(name string, data []byte) {
		if err := tw.WriteHeader(&tar.Header{Name: name, Size: int64(len(data))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	for path, data := range distribution.Schemas() {
		add("crds/"+filepath.Base(path), data)
	}
	pin := regexp.MustCompile(`__[A-Z_]+_DIGEST__`)
	for _, component := range distribution.Components() {
		path := filepath.Join("../../../applications", component.Application, "releases", component.Image+".yaml")
		if filepath.Base(path) == omit {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		data = pin.ReplaceAllLiteral(data, []byte("sha256:"+strings.Repeat("a", 64)))
		add("components/"+filepath.Base(path), data)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return layer.Bytes()
}

func TestPlatformTemplates(t *testing.T) {
	if err := checkBundle(platformBundle(t, "")); err != nil {
		t.Fatal(err)
	}
}

func TestCheckPlatformPin(t *testing.T) {
	const base = "/v2/example/releases/chomage/"
	registry := http.NewServeMux()
	publish := func(layer []byte) string {
		blob := fmt.Sprintf("sha256:%x", sha256.Sum256(layer))
		manifest := fmt.Sprintf(`{"schemaVersion":2,"annotations":{"org.opencontainers.image.version":"8.0.0"},"config":{"digest":%q,"mediaType":"application/vnd.cncf.flux.config.v1+json"},"layers":[{"digest":%q,"size":%d,"mediaType":"application/vnd.cncf.flux.content.v1.tar+gzip"}]}`, blob, blob, len(layer))
		digest := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(manifest)))
		registry.HandleFunc(base+"manifests/"+digest, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
			w.Header().Set("Docker-Content-Digest", digest)
			w.Write([]byte(manifest))
		})
		registry.HandleFunc(base+"blobs/"+blob, func(w http.ResponseWriter, _ *http.Request) { w.Write(layer) })
		return digest
	}
	current := publish(platformBundle(t, ""))
	old := publish(platformBundle(t, "access.yaml"))
	broken := publish([]byte("invalid archive"))
	server := httptest.NewTLSServer(registry)
	defer server.Close()
	r := coreapi.Registry{Repository: strings.TrimPrefix(server.URL, "https://") + "/example"}
	check := func(pin, version string) error {
		app := coreapi.Application{Package: coreapi.Package{Registry: "packages", Name: "releases/chomage"}, Version: version, Digest: pin}
		c := instance.Config{Applications: map[string]coreapi.Application{coreapi.PlatformName: app}, Registries: map[string]coreapi.Registry{"packages": r}}
		return checkPlatform(t.Context(), c, nil, server.Client().Transport)
	}
	if err := check(current, "8.0.0"); err != nil {
		t.Fatal(err)
	}
	if err := check(old, "8.0.0"); !errors.Is(err, ErrIncompatible) || !strings.Contains(err.Error(), flux.AccessController) {
		t.Fatal("missing component not identified", err)
	}
	if err := check(current, "8.0.1"); !errors.Is(err, ErrIncompatible) {
		t.Fatal("accepted inconsistent version", err)
	}
	for _, pin := range []string{broken, "sha256:" + strings.Repeat("a", 64)} {
		if err := check(pin, "8.0.0"); err == nil || errors.Is(err, ErrIncompatible) {
			t.Fatal("mistook a failed read for compatibility evidence", err)
		}
	}
}

func TestReleaseCatalogBoundary(t *testing.T) {
	files := distribution.Schemas()
	const path = "networking/crds/networks.yaml"
	schema := string(files[path])
	files[path] = []byte(strings.Replace(schema, "openAPIV3Schema:", "openAPIV3Schema:\n          description: Updated network schema", 1))
	if !validSchemas(files) {
		t.Fatal("schema revisions must not require a new CLI")
	}
	for reason, bad := range map[string]string{
		"version":            strings.Replace(schema, "name: v1", "name: v2", 1),
		"group":              strings.ReplaceAll(schema, "networking.chomage.dev", "chomage.dev"),
		"multiple documents": schema + "\n---\n" + schema,
		"invalid YAML":       schema + "\ninvalid: [",
	} {
		files[path] = []byte(bad)
		if validSchemas(files) {
			t.Fatalf("accepted incompatible schema (%s)", reason)
		}
	}
	delete(files, path)
	if validSchemas(files) {
		t.Fatal("accepted incomplete schema inventory")
	}
}
