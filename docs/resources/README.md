# Chomage resource reference

All `chomage.dev/v1` resources are namespaced. Each kind links to its field reference. The Kubernetes resource names link to the CRD schemas.

| Kind | Kubernetes resource | Represents |
| --- | --- | --- |
| [Application](application.md) | [applications](../../applications/chomage/crds/chart/crds/applications.yaml) | A Helm release or the Chomage platform bundle |
| [Cluster](cluster.md) | [clusters](../../applications/chomage/crds/chart/crds/clusters.yaml) | The instance's Git source, platform versions and cluster settings |
| [ClusterAccess](cluster-access.md) | [clusteraccesses](../../applications/chomage/crds/chart/crds/clusteraccesses.yaml) | Additional network access to control plane APIs |
| [ClusterMember](cluster-member.md) | [clustermembers](../../applications/chomage/crds/chart/crds/clustermembers.yaml) | One machine's Kubernetes role |
| [Key](key.md) | [keys](../../applications/chomage/crds/chart/crds/keys.yaml) | One encrypted credential |
| [Machine](machine.md) | [machines](../../applications/chomage/crds/chart/crds/machines.yaml) | A host with optional provisioning settings and hardware constraints |
| [Network](network.md) | [networks](../../applications/chomage/crds/chart/crds/networks.yaml) | A private WireGuard subnet |
| [NetworkMember](network-member.md) | [networkmembers](../../applications/chomage/crds/chart/crds/networkmembers.yaml) | One WireGuard peer, its address and its routes |
| [Registry](registry.md) | [registries](../../applications/chomage/crds/chart/crds/registries.yaml) | An OCI repository prefix and optional pull credential |
| [RepositoryApplication](repository-application.md) | [repositoryapplications](../../applications/chomage/crds/chart/crds/repositoryapplications.yaml) | A release with explicit access to the instance repository |
| [RetiredMachine](retired-machine.md) | [retiredmachines](../../applications/chomage/crds/chart/crds/retiredmachines.yaml) | The name and hardware UUID of a withdrawn host |

## Document fields

| Field | Type | Meaning |
| --- | --- | --- |
| `apiVersion` | string | Always `chomage.dev/v1`. |
| `kind` | string | Exact, case-sensitive kind from the index. |
| `metadata.name` | string | Unique within the kind. Names contain 1–63 lowercase letters, digits or hyphens, start with a letter and end with a letter or digit. Some kinds impose shorter limits. |
| `spec` | object | Desired configuration. References use the target's `metadata.name`. |
