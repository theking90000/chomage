# Chomage resource reference

Instance documents use `chomage.dev/v1`. Kubernetes resource names link to namespaced CRD schemas.

| Kind | Kubernetes resource | Represents |
| --- | --- | --- |
| [Application](application.md) | [applications](../../applications/chomage/crds/applications.yaml) | A Helm release or the Chomage platform bundle |
| [Cluster](cluster.md) | [clusters](../../applications/chomage/crds/clusters.yaml) | The instance's Git source, platform versions and cluster settings |
| [ClusterAccess](cluster-access.md) | [clusteraccesses](../../applications/chomage/crds/clusteraccesses.yaml) | Additional network access to control plane APIs |
| [ClusterMember](cluster-member.md) | [clustermembers](../../applications/chomage/crds/clustermembers.yaml) | One machine's Kubernetes role |
| [Key](key.md) | [keys](../../applications/chomage/crds/keys.yaml) | One encrypted credential |
| [KubernetesAccess](kubernetes-access.md) | [kubernetesaccesses](../../applications/chomage/crds/kubernetesaccesses.yaml) | A Kubernetes client with a cluster role or namespaced rules |
| [Machine](machine.md) | [machines](../../applications/chomage/crds/machines.yaml) | A host with optional provisioning settings and hardware constraints |
| [Network](network.md) | [networks](../../applications/chomage/crds/networks.yaml) | A private WireGuard subnet |
| [NetworkMember](network-member.md) | [networkmembers](../../applications/chomage/crds/networkmembers.yaml) | One WireGuard peer, its address and its routes |
| [Permission](permission.md) | [permissions](../../applications/chomage/crds/permissions.yaml) | An Application's access to the editor |
| [Registry](registry.md) | [registries](../../applications/chomage/crds/registries.yaml) | An OCI repository prefix and optional pull credential |
| [RetiredMachine](retired-machine.md) | [retiredmachines](../../applications/chomage/crds/retiredmachines.yaml) | The name and hardware UUID of a withdrawn host |
| [UpdatePolicy](update-policy.md) | [updatepolicies](../../applications/chomage/crds/updatepolicies.yaml) | Artifact selection and publication for one or more Applications |

## Document fields

| Field | Type | Meaning |
| --- | --- | --- |
| `apiVersion` | string | Always `chomage.dev/v1`. |
| `kind` | string | Exact, case-sensitive kind from the index. |
| `metadata.name` | string | Unique within the kind. Names contain 1–63 lowercase letters, digits or hyphens, start with a letter and end with a letter or digit. Some kinds impose shorter limits. |
| `spec` | object | Desired configuration. References use the target's `metadata.name`. |
