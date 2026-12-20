package resources

import (
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func TestApplicationIsolation(t *testing.T) {
	type fields = kubernetes.Fields
	const name = "reader"
	c := config(t)
	c.Applications = map[string]intent.Application{name: {Package: intent.Package{Registry: "packages", Name: "charts/reader"}, Version: "1.0.0"}}
	ns := intent.ApplicationNamespace(name)
	for _, credential := range []string{"", "pull"} {
		c.Registries = map[string]intent.Registry{"packages": {Repository: "registry.example.org/team", Credential: credential}}
		objects := ApplicationResources(c, name, []byte("synthetic"))
		if labels := objects[0].Metadata.Labels; labels[ApplicationLabel] != name || labels["pod-security.kubernetes.io/enforce"] != "restricted" {
			t.Fatal("missing namespace isolation")
		}
		byID := map[string]fields{}
		for _, o := range objects {
			if o.Metadata.Labels[InstanceLabel] != c.Cluster.Trust.SystemUID || o.Metadata.Labels[OwnerLabel] != Owner {
				t.Fatal("missing bootstrap identity", o.Kind)
			}
			if o.Kind != "Namespace" && o.Metadata.Namespace != ns && (o.Kind != "ServiceAccount" || o.Metadata.Name != ns || o.Metadata.Namespace != c.GitOps.WorkloadNamespace) {
				t.Fatal("unexpected object outside target namespace", o.Kind)
			}
			byID[o.Kind+"/"+o.Metadata.Name] = o.Fields
		}
		runtime := byID["ServiceAccount/"+intent.ApplicationAccount]
		if runtime["automountServiceAccountToken"] != false || byID["ServiceAccount/"+ns]["automountServiceAccountToken"] != false {
			t.Fatal("unexpected runtime or installer token mount")
		}
		if (credential != "") != (runtime["imagePullSecrets"] != nil) || (credential != "") != (byID["Secret/"+RegistrySecret] != nil) {
			t.Fatal("unexpected pull credential projection")
		}
		binding := byID["RoleBinding/"+ApplicationInstaller]
		subjects := binding["subjects"].([]fields)
		if len(subjects) != 1 || subjects[0]["name"] != ns || subjects[0]["namespace"] != c.GitOps.WorkloadNamespace || binding["roleRef"].(fields)["name"] != ApplicationInstaller {
			t.Fatal("grant is not isolated to the application installer")
		}
	}
}
