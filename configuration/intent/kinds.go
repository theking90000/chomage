package intent

// EditorGroup separates permission to edit Git from access to live objects.
const EditorGroup = "editor.chomage.dev"

type ResourceKind struct{ Kind, Resource string }

// ResourceKinds keeps the loader, editor and generated RBAC and admission
// rules in sync. Order is significant for comparison with the live rules.
func ResourceKinds() []ResourceKind {
	return []ResourceKind{
		{"Application", "applications"}, {"Cluster", "clusters"}, {"Registry", "registries"},
		{"Machine", "machines"}, {"RetiredMachine", "retiredmachines"},
		{"ClusterMember", "clustermembers"}, {"ClusterAccess", "clusteraccesses"},
		{"Network", "networks"}, {"NetworkMember", "networkmembers"}, {"Key", "keys"}, {"Permission", "permissions"},
		{"KubernetesAccess", "kubernetesaccesses"}, {"UpdatePolicy", "updatepolicies"},
	}
}

// ResourceName returns the Kubernetes plural, or empty for an unknown kind.
func ResourceName(kind string) string {
	for _, definition := range ResourceKinds() {
		if definition.Kind == kind {
			return definition.Resource
		}
	}
	return ""
}
