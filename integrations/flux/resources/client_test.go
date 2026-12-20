package resources

import (
	"reflect"
	"strings"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func TestClientIsolation(t *testing.T) {
	type fields = kubernetes.Fields
	const name = "console"
	c := config(t)
	c.Registries = map[string]intent.Registry{"packages": {Repository: "registry.example.org/team", Credential: "pull"}}
	c.Applications = map[string]intent.Application{name: {Package: intent.Package{Registry: "packages", Name: "charts/console"}, Version: "1.0.0", Values: fields{"message": "instance"}}}
	c.Permissions = map[string]intent.Permission{"read": {Application: name, Rules: []intent.PermissionRule{{APIGroups: []string{intent.EditorGroup}, Resources: []string{"applications"}, Verbs: []string{"get"}}}}}
	pin := "sha256:" + strings.Repeat("a", 64)
	ns := intent.ClientNamespace(name)
	objects := ClientResources(c, name, pin, []byte("synthetic"))
	if labels := objects[0].Metadata.Labels; labels[EditorClientLabel] != "true" || labels["pod-security.kubernetes.io/enforce"] != "restricted" {
		t.Fatal("missing isolation")
	}
	byID := map[string]fields{}
	for _, o := range objects {
		if o.Metadata.Labels[InstanceLabel] != c.Cluster.Trust.SystemUID || o.Metadata.Labels[OwnerLabel] != Owner || o.Kind != "Namespace" && o.Metadata.Namespace != ns {
			t.Fatal("wrong client scope", o.Kind)
		}
		if o.Kind == "Secret" && o.Metadata.Name != RegistrySecret {
			t.Fatal("unexpected credential")
		}
		byID[o.Kind+"/"+o.Metadata.Name] = fluxSpec(o)
	}
	role := objects[len(objects)-2]
	if role.Kind != "Role" || !reflect.DeepEqual(role.Fields["rules"], c.EditorRules(name)) || objects[len(objects)-1].Kind != "RoleBinding" {
		t.Fatal("grant must come last")
	}
	sa := byID["ServiceAccount/"+ClientAccount]
	if sa["automountServiceAccountToken"] != false || sa["imagePullSecrets"] == nil {
		t.Fatal("unexpected runtime identity")
	}
	source := byID["OCIRepository/"+name]["spec"].(fields)
	if source["ref"].(fields)["digest"] != pin || source["secretRef"].(fields)["name"] != RegistrySecret {
		t.Fatal("missing chart pin or credentials")
	}
	hr := byID["HelmRelease/"+name]["spec"].(fields)
	if hr["serviceAccountName"] != ApplicationInstaller || !reflect.DeepEqual(hr["values"], c.Applications[name].Values) {
		t.Fatal("wrong release installer or values")
	}
	renderer := hr["postRenderers"].([]any)[0].(fields)["kustomize"].(fields)
	if len(renderer["patches"].([]any)) != 3 {
		t.Fatal("missing runtime identity overrides")
	}
}
