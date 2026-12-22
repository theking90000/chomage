package source

import (
	"reflect"
	"slices"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/editor/api"
	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/distribution"
)

const PermissionPrefix = "permission-"

// PermissionGrant renders one validated Permission. Independent grants to the
// same application have independent bindings and can be withdrawn separately.
func PermissionGrant(syncNS, name string, p editorapi.Permission, applicationUID string) (rbacv1.Role, rbacv1.RoleBinding) {
	meta := metav1.ObjectMeta{Namespace: syncNS, Name: PermissionPrefix + name}
	role := rbacv1.Role{
		TypeMeta:   metav1.TypeMeta{APIVersion: rbacv1.SchemeGroupVersion.String(), Kind: "Role"},
		ObjectMeta: meta,
	}
	for _, r := range p.Rules {
		rule := rbacv1.PolicyRule{
			APIGroups: []string{editorapi.GitGroup},
			Verbs:     slices.Clone(r.Verbs), ResourceNames: slices.Clone(r.ResourceNames),
		}
		// Native '*' also grants every subresource. A declaration using '*'
		// grants only the current base resources, never ciphertext access.
		group, resources := r.APIGroups[0], r.Resources
		if slices.Contains(resources, "*") {
			resources = distribution.Catalog().GroupResources(group)
		}
		for _, resource := range resources {
			rule.Resources = append(rule.Resources, editorapi.GitResource(group, resource))
		}
		if catalog.ExternalGroup(group) {
			// Preflight keeps the same verb and name restrictions. The editor
			// checks the qualified plural separately after loading the catalog.
			rule.Resources = append(rule.Resources, editorapi.GitCatalog)
		}
		role.Rules = append(role.Rules, rule)
	}
	binding := rbacv1.RoleBinding{
		TypeMeta:   metav1.TypeMeta{APIVersion: rbacv1.SchemeGroupVersion.String(), Kind: "RoleBinding"},
		ObjectMeta: meta,
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: meta.Name},
		Subjects:   []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Namespace: coreapi.ApplicationNamespace(p.Application), Name: coreapi.ApplicationAccount(applicationUID)}},
	}
	return role, binding
}

// PermissionMatches compares the complete access-bearing fields of one
// normalized RBAC object. The caller verifies identity and ownership.
func PermissionMatches(desired, live map[string]any) bool {
	if desired["rules"] != nil {
		return reflect.DeepEqual(desired["rules"], live["rules"])
	}
	return desired["roleRef"] != nil && desired["subjects"] != nil &&
		reflect.DeepEqual(desired["roleRef"], live["roleRef"]) && reflect.DeepEqual(desired["subjects"], live["subjects"])
}
