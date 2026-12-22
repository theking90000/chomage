package resources

import (
	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const (
	SharedInstaller   = "chomage-release-shared"
	IsolatedInstaller = "chomage-release-isolated"
)

// Bootstrap defines the complete authority available to workload installers.
// The access controller can bind these roles only in workload namespaces.
func WorkloadRoles() []kubernetes.Object {
	type fields = kubernetes.Fields
	const api = "rbac.authorization.k8s.io/v1"
	verbs := resourceVerbs()
	rules := []fields{
		{"apiGroups": []string{""}, "resources": []string{"configmaps", "services", "secrets", "pods"}, "verbs": verbs},
		{"apiGroups": []string{""}, "resources": []string{"events"}, "verbs": []string{"get", "list", "watch"}},
		{"apiGroups": []string{""}, "resources": []string{"persistentvolumeclaims"}, "verbs": []string{"get", "list", "watch", "create", "update", "patch"}},
		{"apiGroups": []string{"apps"}, "resources": []string{"deployments", "statefulsets", "daemonsets"}, "verbs": verbs},
		{"apiGroups": []string{"apps"}, "resources": []string{"replicasets", "controllerrevisions"}, "verbs": []string{"get", "list", "watch"}},
		{"apiGroups": []string{"batch"}, "resources": []string{"jobs", "cronjobs"}, "verbs": verbs},
		{"apiGroups": []string{"networking.k8s.io"}, "resources": []string{"networkpolicies", "ingresses"}, "verbs": verbs},
		{"apiGroups": []string{"policy"}, "resources": []string{"poddisruptionbudgets"}, "verbs": verbs},
		{"apiGroups": []string{"autoscaling"}, "resources": []string{"horizontalpodautoscalers"}, "verbs": verbs},
	}
	shared := append(rules, fields{"apiGroups": []string{""}, "resources": []string{"serviceaccounts"}, "verbs": verbs})
	return []kubernetes.Object{
		kubernetes.Resource(api, "ClusterRole", "", IsolatedInstaller, fields{"rules": rules}),
		kubernetes.Resource(api, "ClusterRole", "", SharedInstaller, fields{"rules": shared}),
	}
}

// WorkloadAccess returns the boundary in dependency order. The Application
// controller observes the installer account as the signal that access is ready.
// The installer lives outside the workload namespace so charts cannot run as it.
func WorkloadAccess(instance, target, uid string) []kubernetes.Object {
	type fields = kubernetes.Fields
	space := namespace(target)
	role := SharedInstaller
	if uid != "" {
		role = IsolatedInstaller
		space.Metadata.Labels[coreapi.ApplicationLabel] = target[len(coreapi.ApplicationPrefix):]
	}
	binding := kubernetes.Resource("rbac.authorization.k8s.io/v1", "RoleBinding", target, coreapi.ApplicationInstaller, fields{
		"roleRef":  fields{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": role},
		"subjects": []fields{{"kind": "ServiceAccount", "namespace": coreapi.DefaultWorkloads, "name": target}},
	})
	account := func(ns, name string) kubernetes.Object {
		return kubernetes.Resource("v1", "ServiceAccount", ns, name, fields{"automountServiceAccountToken": false})
	}
	objects := []kubernetes.Object{space, binding}
	if uid != "" {
		objects = append(objects, account(target, coreapi.ApplicationAccount(uid)))
	}
	objects = append(objects, account(coreapi.DefaultWorkloads, target))
	for i := range objects {
		labels := objects[i].Metadata.Labels
		if labels == nil {
			labels = map[string]string{}
			objects[i].Metadata.Labels = labels
		}
		labels[OwnerLabel] = intent.WorkloadOwner
		labels[InstanceLabel] = instance
		if uid != "" && objects[i].Kind != "Namespace" {
			labels[coreapi.ApplicationUIDLabel] = uid
		}
	}
	return objects
}
