package editor

import (
	"bytes"
	"maps"
	"os"
	"strings"
	"testing"

	editing "github.com/theking90000/chomage/configuration/editor"
	"github.com/theking90000/chomage/configuration/intent"
)

func TestStageApplicationAPI(t *testing.T) {
	const appPath = "services/example.yaml"
	files := intent.Files{appPath: []byte(`apiVersion: chomage.dev/v1
kind: Cluster
metadata: {name: home}
spec:
  repository: ssh://git@git.example.org/group/instance.git
  talos: v1.14.8
  kubernetes: v1.37.1
  flux: v2.10.2
---
apiVersion: chomage.dev/v1
kind: Registry
metadata: {name: community}
spec:
  repository: example.org/community
---
apiVersion: chomage.dev/v1
kind: Application
metadata: {name: welcome}
spec:
  package: {registry: community, name: charts/http}
  version: 1.0.0 # keep this note
  namespace: isolated
`)}
	raw, err := os.ReadFile("../../../applications/http/chart/crds/httpmessages.yaml")
	must(t, err)
	api := intent.ApplicationAPI{Repository: "example.org/community/charts/http", Digest: "sha256:" + strings.Repeat("a", 64), Definitions: []string{string(raw)}}
	stage := func(current intent.Files, version string) (intent.Files, intent.Config, error) {
		return editing.Transact(current, func(draft intent.Files) error {
			return stageApplicationAPI(draft, "welcome", version, api)
		})
	}
	pinned, c, err := stage(files, "1.0.0")
	must(t, err)
	if c.Applications["welcome"].Digest != api.Digest || c.ApplicationAPIs["welcome"].Digest != api.Digest || c.ApplicationAPIs["welcome"].Controller ||
		bytes.Contains(files[appPath], []byte("digest:")) {
		t.Fatal("expected one atomic pin proposal")
	}
	same, _, err := stage(pinned, "1.0.0")
	must(t, err)
	if !maps.EqualFunc(same, pinned, bytes.Equal) {
		t.Fatal("unchanged import rewrote the checkout")
	}
	pinned, err = editing.Prepare(pinned, []editing.Operation{{Op: "patch", Group: intent.CoreGroup, Kind: "ApplicationAPI", Name: "welcome", Patch: map[string]any{"controller": true}}})
	must(t, err)
	api.Digest = "sha256:" + strings.Repeat("b", 64)
	updated, c, err := stage(pinned, "2.0.0")
	must(t, err)
	if !c.ApplicationAPIs["welcome"].Controller || !bytes.Contains(updated[appPath], []byte("2.0.0 # keep this note")) ||
		c.Applications["welcome"].Digest != api.Digest || c.ApplicationAPIs["welcome"].Digest != api.Digest {
		t.Fatal("refresh must preserve comments and update both pins")
	}
	api.Definitions = []string{"invalid"}
	if invalid, _, err := stage(updated, "3.0.0"); err == nil || invalid != nil {
		t.Fatal("invalid import retained a partial pin change")
	}
}
