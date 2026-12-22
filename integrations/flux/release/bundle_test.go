package release

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/theking90000/chomage/distribution"
	"github.com/theking90000/chomage/integrations/flux/resources"
)

// A new CLI must be able to select the bundle published from its own tree.
func TestPlatformTemplates(t *testing.T) {
	seen := map[string]bool{}
	if !validSchemas(distribution.Schemas()) {
		t.Fatal("discovery rejected the distribution schemas")
	}
	files, err := filepath.Glob("../../../distribution/components/*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	pin := regexp.MustCompile(`__[A-Z_]+_DIGEST__`)
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		data = pin.ReplaceAllLiteral(data, []byte("sha256:"+strings.Repeat("a", 64)))
		if !validComponents(data, seen) {
			t.Fatalf("discovery rejected %s", path)
		}
	}
	if len(seen) != len(resources.PlatformComponents()) {
		t.Fatal("incomplete platform bundle")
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
