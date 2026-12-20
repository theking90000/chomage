# Chomage resource reference

All `chomage.dev/v1` resources are namespaced. Each kind links to its field reference. The Kubernetes resource names link to the CRD schemas.

| Kind | Kubernetes resource | Represents |
| --- | --- | --- |
| [Application](application.md) | [applications](../../applications/chomage/crds/chart/crds/applications.yaml) | A Helm release or the Chomage platform bundle |
| [Cluster](cluster.md) | [clusters](../../applications/chomage/crds/chart/crds/clusters.yaml) | The instance's Git source, platform versions and cluster settings |
| [ClusterAccess](cluster-access.md) | [clusteraccesses](../../applications/chomage/crds/chart/crds/clusteraccesses.yaml) | Additional network access to control plane APIs |
| [ClusterMember](cluster-member.md) | [clustermembers](../../applications/chomage/crds/chart/crds/clustermembers.yaml) | One machine's Kubernetes role |
| [Key](key.md) | [keys](../../applications/chomage/crds/chart/crds/keys.yaml) | One encrypted credential |
| [Machine](machine.md) | [machines](../../applications/chomage/crds/chart/crds/machines.yaml) | A host, its SSH address and optional hardware constraints |
| [Network](network.md) | [networks](../../applications/chomage/crds/chart/crds/networks.yaml) | A private WireGuard subnet |
| [NetworkMember](network-member.md) | [networkmembers](../../applications/chomage/crds/chart/crds/networkmembers.yaml) | One WireGuard peer, its address and its routes |
| [Registry](registry.md) | [registries](../../applications/chomage/crds/chart/crds/registries.yaml) | An OCI repository prefix and optional pull credential |
| [RepositoryApplication](repository-application.md) | [repositoryapplications](../../applications/chomage/crds/chart/crds/repositoryapplications.yaml) | A release with explicit access to the instance repository |
| [RetiredMachine](retired-machine.md) | [retiredmachines](../../applications/chomage/crds/chart/crds/retiredmachines.yaml) | The name and hardware UUID of a withdrawn host |
| [Tunnel](tunnel.md) | [tunnels](../../applications/chomage/crds/chart/crds/tunnels.yaml) | Historical WireGuard assignments, retained for inspection only |

## Document fields

| Field | Type | Meaning |
| --- | --- | --- |
| `apiVersion` | string | Always `chomage.dev/v1`. |
| `kind` | string | Exact, case-sensitive kind from the index. |
| `metadata.name` | string | Unique within the kind. Names contain 1–63 lowercase letters, digits or hyphens, start with a letter and end with a letter or digit. Some kinds impose shorter limits. |
| `spec` | object | Desired configuration. References use the target's `metadata.name`. |

These four fields form the entire Git document. Flux supplies the workload namespace. The pair `kind` and `metadata.name` identifies the resource across files.

The [instance loader](../../configuration/intent/) reads `*.yaml` files recursively. A line containing only `---` separates documents. Strings such as `"on"` and `"yes"` need quotes. Booleans use unquoted `true` or `false`. Optional fields can be omitted. Nulls, anchors, aliases, merges and explicit YAML tags are invalid.

The references include instance validation rules in addition to the Kubernetes schema. `chomage --validate` checks the collection offline. Requirements specific to installation or delivery are marked separately.

## Status conditions

`status` exists only in Kubernetes. Application and Network report a `Ready` condition. A current result has both observed generations equal to `metadata.generation`.

| Field | Type | Meaning |
| --- | --- | --- |
| `status.observedGeneration` | integer | Most recent resource generation the controller evaluated. |
| `status.conditions` | list of objects | Observations keyed by condition type. |
| `status.conditions[].type` | string | Name of the observation, such as `Ready`. |
| `status.conditions[].status` | string | `True`, `False` or `Unknown`. |
| `status.conditions[].observedGeneration` | integer | Resource generation this condition describes. |
| `status.conditions[].lastTransitionTime` | timestamp | When the condition last changed between states. |
| `status.conditions[].reason` | string | Machine-readable reason for the state. |
| `status.conditions[].message` | string | Additional detail, which may be empty. |
