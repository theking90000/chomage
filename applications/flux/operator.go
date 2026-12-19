package flux

import "github.com/theking90000/chomage/integrations/kubernetes"

const Operator = "chomage-operator"

// Keep the controller identity out of the namespace where charts can launch Pods.
// Its token can only read Applications, publish their status and manage releases.
func operatorResources(syncNS, apps, image string, private bool) []kubernetes.Object {
	type fields = kubernetes.Fields
	const rbac = "rbac.authorization.k8s.io"
	labels := fields{"app.kubernetes.io/name": Operator}
	container := fields{
		"name": Operator, "image": image, "imagePullPolicy": "IfNotPresent", "args": []string{apps},
		"securityContext": fields{"allowPrivilegeEscalation": false, "readOnlyRootFilesystem": true, "capabilities": fields{"drop": []string{"ALL"}}},
		"resources":       fields{"requests": fields{"cpu": "10m", "memory": "32Mi"}, "limits": fields{"memory": "128Mi"}},
	}
	pod := fields{
		"serviceAccountName": Operator, "terminationGracePeriodSeconds": int64(30),
		"securityContext": fields{"runAsNonRoot": true, "seccompProfile": fields{"type": "RuntimeDefault"}},
		"tolerations":     []fields{{"key": "node-role.kubernetes.io/control-plane", "operator": "Exists", "effect": "NoSchedule"}},
		"containers":      []fields{container},
	}
	if private {
		pod["imagePullSecrets"] = []fields{{"name": RegistrySecret}}
	}
	return []kubernetes.Object{
		kubernetes.Resource("v1", "ServiceAccount", syncNS, Operator, fields{"automountServiceAccountToken": true}),
		kubernetes.Resource(rbac+"/v1", "Role", apps, Operator, fields{"rules": []fields{
			{"apiGroups": []string{"chomage.dev"}, "resources": []string{"applications"}, "verbs": []string{"get", "list", "watch"}},
			{"apiGroups": []string{"chomage.dev"}, "resources": []string{"applications/status"}, "verbs": []string{"update"}},
			{"apiGroups": []string{"helm.toolkit.fluxcd.io"}, "resources": []string{"helmreleases"}, "verbs": []string{"get", "list", "watch", "create", "update"}},
		}}),
		kubernetes.Resource(rbac+"/v1", "RoleBinding", apps, Operator, fields{
			"roleRef":  fields{"apiGroup": rbac, "kind": "Role", "name": Operator},
			"subjects": []fields{{"kind": "ServiceAccount", "name": Operator, "namespace": syncNS}},
		}),
		kubernetes.Resource("apps/v1", "Deployment", syncNS, Operator, fields{"spec": fields{
			"replicas": 1, "selector": fields{"matchLabels": labels},
			"template": fields{"metadata": fields{"labels": labels}, "spec": pod},
		}}),
	}
}
