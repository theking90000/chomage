# Chomage resource reference

Chomage resources describe the components of your infrastructure and the relationships between them.

A [Machine](machine.md) can belong to several [Networks](network.md). Each [NetworkMember](network-member.md) gives it an address on one of those networks. A [ClusterMember](cluster-member.md) assigns it a role in the cluster.

You declare the desired state of your infrastructure in a private Git repository. Flux keeps the resources in your cluster in sync with `main`. The Chomage operator and other controllers continuously reconcile the cluster with those declarations.

You can update an application’s Helm values through Git alone. Other changes, such as adding a WireGuard peer to a machine, require privileges that remain on your workstation. After pushing those changes to `main`, run `chomage` to apply them.

## Resources

| Kind | What it describes | Kubernetes schema |
| --- | --- | --- |
| [Application](application.md) | An application to deploy or the Chomage platform itself | [applications](../../applications/chomage/crds/applications.yaml) |
| [Cluster](cluster.md) | The Kubernetes cluster and its configuration | [clusters](../../applications/chomage/crds/clusters.yaml) |
| [ClusterAccess](cluster-access.md) | Which control plane APIs a peer can reach | [clusteraccesses](../../applications/chomage/crds/clusteraccesses.yaml) |
| [ClusterMember](cluster-member.md) | A machine’s role in the cluster | [clustermembers](../../applications/chomage/crds/clustermembers.yaml) |
| [Key](key.md) | One encrypted credential | [keys](../../applications/chomage/crds/keys.yaml) |
| [KubernetesAccess](kubernetes-access.md) | A client’s permissions in Kubernetes | [kubernetesaccesses](../../applications/chomage/crds/kubernetesaccesses.yaml) |
| [Machine](machine.md) | A host in your infrastructure | [machines](../../applications/chomage/crds/machines.yaml) |
| [Network](network.md) | A private WireGuard subnet | [networks](../../applications/chomage/crds/networks.yaml) |
| [NetworkMember](network-member.md) | A peer on a WireGuard network | [networkmembers](../../applications/chomage/crds/networkmembers.yaml) |
| [Permission](permission.md) | An Application’s access to resources in Git | [permissions](../../applications/chomage/crds/permissions.yaml) |
| [Registry](registry.md) | An OCI repository prefix and optional pull credential | [registries](../../applications/chomage/crds/registries.yaml) |
| [RetiredMachine](retired-machine.md) | The identity of a machine withdrawn from the cluster | [retiredmachines](../../applications/chomage/crds/retiredmachines.yaml) |
| [UpdatePolicy](update-policy.md) | Which releases to follow and whether to update Git automatically | [updatepolicies](../../applications/chomage/crds/updatepolicies.yaml) |

## Document fields

Each resource occupies one YAML document. Chomage reads `.yaml` files recursively. You can group several resources in one file by separating them with `---`.

A resource’s kind and name identify it throughout the repository. You can move it to another file without changing any references to it.

| Field | Type | Meaning |
| --- | --- | --- |
| `apiVersion` | string | `chomage.dev/v1` |
| `kind` | string | One of the resource kinds listed above. |
| `metadata.name` | string | Unique within the kind. Use up to 63 lowercase letters, digits or hyphens. Start with a letter and end with a letter or digit. Some kinds have a shorter limit. |
| `spec` | object | The desired configuration. References use the other resource’s `metadata.name`. |

Some resources also report their `status` in Kubernetes. Compare `status.observedGeneration` with `metadata.generation` to see whether it reflects the current specification. Omit `status` from Git.
