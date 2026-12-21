package resources

import (
	"slices"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func TestWorkloadAuthority(t *testing.T) {
	for _, uid := range []string{"", "11111111-2222-3333-4444-555555555555"} {
		target := intent.WorkloadPrefix + "git"
		if uid != "" {
			target = intent.ApplicationNamespace("console")
		}
		objects := WorkloadAccess(config(t), target, uid)
		binding := objects[len(objects)-1]
		subject := binding.Fields["subjects"].([]kubernetes.Fields)[0]
		if subject["name"] != target || subject["namespace"] != intent.DefaultWorkloads || binding.Metadata.Namespace != target || binding.Fields["roleRef"].(kubernetes.Fields)["kind"] != "Role" {
			t.Fatal("installer must be confined to its workload namespace")
		}
		accounts := false
		for _, rule := range objects[len(objects)-3].Fields["rules"].([]kubernetes.Fields) {
			for _, r := range rule["resources"].([]string) {
				switch r {
				case "serviceaccounts":
					accounts = true
				case "persistentvolumeclaims":
					if slices.Contains(rule["verbs"].([]string), "delete") {
						t.Fatal("installer can erase storage")
					}
				case "*", "roles", "rolebindings", "serviceaccounts/token", "namespaces", "helmreleases":
					t.Fatal("excess privilege", r)
				}
			}
		}
		if accounts != (uid == "") {
			t.Fatal("isolated clients must not manage their own identity")
		}
	}
}
