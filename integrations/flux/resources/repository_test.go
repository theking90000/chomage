package resources

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func repoFixture(t *testing.T, access string) (intent.Config, []kubernetes.Object) {
	t.Helper()
	c := config(t)
	c.Charts = "oci://registry.example.invalid/charts"
	c.Registries = map[string]intent.Registry{"packages": {Repository: "registry.example.org/project"}}
	c.Applications = map[string]intent.Application{"ordinary": {Package: intent.Package{Registry: "packages", Name: "http"}, Version: "1.0.0", Values: map[string]any{"message": "ordinary-payload"}}}
	f, err := intent.Split(c)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile("../../../tests/fixtures/repository-application.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var writer []byte
	if access == "write" {
		writer = []byte("fixture-writer")
		b = bytes.Replace(b, []byte("access: read"), []byte("access: write"), 1)
	}
	f["review.yaml"] = b
	c, err = f.Compile()
	if err != nil {
		t.Fatal(err)
	}
	resources, err := RepositoryResources(c, []byte("fixture-reader"), writer, []byte("fixture-host"), nil)
	if err != nil {
		t.Fatal(err)
	}
	return c, resources
}

func TestPrivateRepositoryPulls(t *testing.T) {
	c, _ := repoFixture(t, "read")
	c.Registry = "packages"
	c.Registries = map[string]intent.Registry{"packages": {Repository: "registry.example.invalid/chomage", Credential: "pull"}}
	c.Charts = "oci://registry.example.invalid/chomage/charts"
	objects, err := RepositoryResources(c, []byte("reader"), nil, []byte("host"), []byte("private-pull"))
	if err != nil {
		t.Fatal(err)
	}
	if objects[1].Metadata.Name != RegistrySecret || objects[1].Metadata.Namespace != RepositoryNamespace || objects[2].Kind != "OCIRepository" {
		t.Fatal("missing registry secret before source")
	}
	source, _ := json.Marshal(objects[2])
	release, _ := json.Marshal(objects[len(objects)-1])
	if !bytes.Contains(source, []byte(`"secretRef":{"name":"chomage-registry"}`)) || !bytes.Contains(release, []byte(`"pullSecrets":["chomage-registry"]`)) {
		t.Fatal("missing private chart or image reference")
	}
	if _, ok := c.Applications["console"].RepositoryImage(); !ok {
		t.Fatal("mutated the desired image")
	}
}

func TestRepositorySeparation(t *testing.T) {
	for _, access := range []string{"read", "write"} {
		c, resources := repoFixture(t, access)
		if got := resources[len(resources)-1]; got.Kind != "HelmRelease" || got.Metadata.Name != "console" {
			t.Fatal("missing approved repository release")
		}
		secrets := map[string]bool{}
		for _, o := range resources {
			b, err := json.Marshal(o)
			if err != nil {
				t.Fatal(err)
			}
			raw := string(b)
			if o.Metadata.Labels[InstanceLabel] != c.Cluster.Trust.SystemUID || strings.Contains(raw, `"*"`) || o.Metadata.Namespace == c.GitOps.WorkloadNamespace {
				t.Fatal("unisolated authority", o.Kind)
			}
			if o.Kind == "Secret" {
				if o.Fields["immutable"] != true || o.Metadata.Namespace != RepositoryNamespace {
					t.Fatal("misplaced credentials")
				}
				data := o.Fields["data"].(kubernetes.Fields)
				if len(data) != 3 || data["repository"] != base64.StdEncoding.EncodeToString([]byte(c.GitOps.Repository)) {
					t.Fatal("unexpected credential projection")
				}
				secrets[o.Metadata.Name] = true
			} else if strings.Contains(raw, base64.StdEncoding.EncodeToString([]byte("fixture-reader"))) || strings.Contains(raw, base64.StdEncoding.EncodeToString([]byte("fixture-writer"))) {
				t.Fatal("credentials in non-secret object")
			}
			if o.Kind == "Role" && o.Metadata.Namespace == c.GitOps.SyncNamespace {
				rules := o.Fields["rules"].([]kubernetes.Fields)
				if len(rules) != 2 || strings.Contains(raw, "secrets") || strings.Contains(raw, "patch") {
					t.Fatal("excessive runtime permissions")
				}
				for _, rule := range rules {
					if strings.Join(rule["verbs"].([]string), ",") != "get" || strings.Join(rule["resourceNames"].([]string), ",") != Binding {
						t.Fatal("unnamed runtime reads")
					}
				}
			}
			if o.Kind == "OCIRepository" && (!strings.Contains(raw, "oci://registry.example.org/project/charts/console") || !strings.Contains(raw, c.Applications["console"].Repository.ChartDigest) || !strings.Contains(raw, `"operation":"copy"`)) {
				t.Fatal("missing chart pin")
			}
		}
		if !secrets[RepositoryReader] || secrets[RepositoryWriter] != (access == "write") || len(secrets) != map[string]int{"read": 1, "write": 2}[access] {
			t.Fatal("wrong role keys")
		}
		c.GitOps.SyncNamespace = RepositoryNamespace
		if CheckRepositoryClient(c) == nil {
			t.Fatal("accepted colliding namespaces")
		}
	}
}
