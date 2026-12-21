package resources

import (
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

// WorkloadAccess is installed once by bootstrap. The Helm principal lives
// outside the workload namespace so charts cannot run as their installer.
// A namespace is a trust boundary: charts within it can use each other's
// credentials. Editor clients must always occupy a dedicated namespace.
func WorkloadAccess(c intent.Config, target, uid string) []kubernetes.Object {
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
	space := namespace(target)
	installer := kubernetes.Resource("v1", "ServiceAccount", intent.DefaultWorkloads, target, fields{"automountServiceAccountToken": false})
	objects := []kubernetes.Object{space}
	if uid == "" {
		rules = append(rules, fields{"apiGroups": []string{""}, "resources": []string{"serviceaccounts"}, "verbs": verbs})
	} else {
		space.Metadata.Labels[intent.ApplicationLabel] = target[len(intent.ApplicationPrefix):]
		installer.Metadata.Labels = map[string]string{intent.ApplicationUIDLabel: uid}
		runtime := kubernetes.Resource("v1", "ServiceAccount", target, intent.ApplicationAccount(uid), fields{"automountServiceAccountToken": false})
		objects = append(objects, runtime)
	}
	// Activate last, after the namespace, runtime and Role are established.
	return Owned(c, append(objects,
		kubernetes.Resource(api, "Role", target, intent.ApplicationInstaller, fields{"rules": rules}),
		installer,
		kubernetes.Resource(api, "RoleBinding", target, intent.ApplicationInstaller, fields{
			"roleRef":  fields{"apiGroup": "rbac.authorization.k8s.io", "kind": "Role", "name": intent.ApplicationInstaller},
			"subjects": []fields{{"kind": "ServiceAccount", "namespace": intent.DefaultWorkloads, "name": target}},
		})))
}
