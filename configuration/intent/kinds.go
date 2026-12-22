package intent

const (
	CoreGroup       = "chomage.dev"
	NetworkingGroup = "networking.chomage.dev"
	EditorGroup     = "editor.chomage.dev"
	UpdaterGroup    = "updater.chomage.dev"
	CoreAPIVersion  = CoreGroup + "/v1"
)

type ResourceKind struct{ Group, Kind, Resource string }

// ResourceKinds keeps the loader, editor and generated RBAC and admission
// rules in sync. Order is significant for comparison with the live rules.
func ResourceKinds() []ResourceKind {
	return []ResourceKind{
		{CoreGroup, "Application", "applications"},
		{CoreGroup, "Cluster", "clusters"},
		{CoreGroup, "Registry", "registries"},
		{CoreGroup, "Machine", "machines"},
		{CoreGroup, "RetiredMachine", "retiredmachines"},
		{CoreGroup, "ClusterMember", "clustermembers"},
		{CoreGroup, "Key", "keys"},
		{CoreGroup, "KubernetesAccess", "kubernetesaccesses"},
		{NetworkingGroup, "ClusterAccess", "clusteraccesses"},
		{NetworkingGroup, "Network", "networks"},
		{NetworkingGroup, "NetworkMember", "networkmembers"},
		{EditorGroup, "Permission", "permissions"},
		{UpdaterGroup, "UpdatePolicy", "updatepolicies"},
	}
}

// Group is for callers that know the built-in kind they are constructing.
// Always validate incoming declarations and requests with their own group.
func Group(kind string) string {
	for _, d := range ResourceKinds() {
		if d.Kind == kind {
			return d.Group
		}
	}
	return ""
}

func APIVersion(kind string) string {
	if group := Group(kind); group != "" {
		return group + "/v1"
	}
	return ""
}

// GroupResources lists the base resources covered by a group-scoped read.
func GroupResources(group string) []string {
	var resources []string
	for _, d := range ResourceKinds() {
		if d.Group == group {
			resources = append(resources, d.Resource)
		}
	}
	return resources
}

// ResourceName returns the Kubernetes plural, or empty for an unknown pair.
func ResourceName(group, kind string) string {
	for _, d := range ResourceKinds() {
		if d.Group == group && d.Kind == kind {
			return d.Resource
		}
	}
	return ""
}

type GroupKind struct {
	Group string `json:"group"`
	Kind  string `json:"kind"`
}

// ResourceID identifies a declaration independently of file layout and API version.
type ResourceID struct {
	Group string `json:"group"`
	Kind  string `json:"kind"`
	Name  string `json:"name"`
}

func (id ResourceID) GroupKind() GroupKind {
	return GroupKind{id.Group, id.Kind}
}

// ID constructs the identity of a built-in resource.
func ID(kind, name string) ResourceID {
	return ResourceID{Group(kind), kind, name}
}
