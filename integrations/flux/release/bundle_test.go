package release

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/flux/resources"
)

// A new CLI must be able to select the bundle published from its own tree.
func TestPlatformTemplates(t *testing.T) {
	const root = "../../../applications/chomage/"
	seen := map[string]bool{}
	pin := regexp.MustCompile(`__[A-Z_]+_DIGEST__`)
	for dir, validate := range map[string]func(map[string]any) bool{
		"crds": definition, "release/components": component,
	} {
		files, err := filepath.Glob(root + dir + "/*.yaml")
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range files {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			data = pin.ReplaceAllLiteral(data, []byte("sha256:"+strings.Repeat("a", 64)))
			if !validDocuments(data, seen, validate) {
				t.Fatalf("discovery rejected %s", path)
			}
		}
	}
	if len(seen) != len(intent.ResourceKinds())+len(resources.PlatformComponents()) {
		t.Fatal("incomplete platform bundle")
	}
}
