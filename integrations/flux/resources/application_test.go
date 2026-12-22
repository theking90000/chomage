package resources

import (
	"slices"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func TestWorkloadAuthority(t *testing.T) {
	for _, uid := range []string{"", "11111111-2222-3333-4444-555555555555"} {
		target := coreapi.WorkloadPrefix + "git"
		if uid != "" {
			target = coreapi.ApplicationNamespace("console")
		}
		objects := WorkloadAccess(config(t).Cluster.Trust.SystemUID, target, uid)
		binding := objects[1]
		installer := objects[len(objects)-1]
		if installer.Kind != "ServiceAccount" || installer.Metadata.Namespace != coreapi.DefaultWorkloads || installer.Metadata.Name != target || installer.Metadata.Labels[coreapi.ApplicationUIDLabel] != uid || installer.Metadata.Labels[OwnerLabel] != intent.WorkloadOwner {
			t.Fatal("installer identity must match the workload boundary")
		}
		roleName := SharedInstaller
		if uid != "" {
			roleName = IsolatedInstaller
		}
		ref := binding.Fields["roleRef"].(kubernetes.Fields)
		if ref["name"] != roleName || ref["kind"] != "ClusterRole" {
			t.Fatal("unexpected installer role")
		}
		subject := binding.Fields["subjects"].([]kubernetes.Fields)[0]
		if subject["name"] != target || subject["namespace"] != coreapi.DefaultWorkloads || binding.Metadata.Namespace != target {
			t.Fatal("installer must be confined to its workload namespace")
		}
		accounts := false
		roles := WorkloadRoles()
		i := slices.IndexFunc(roles, func(role kubernetes.Object) bool { return role.Kind == "ClusterRole" && role.Metadata.Name == roleName })
		if i < 0 {
			t.Fatal("missing installer role")
		}
		for _, rule := range roles[i].Fields["rules"].([]kubernetes.Fields) {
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
