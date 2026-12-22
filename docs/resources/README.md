# Chomage resource reference

The API group, kind and name identify a resource. For example, in `apiVersion: networking.chomage.dev/v1`, the group is `networking.chomage.dev` and the version is `v1`.

## [Core](../applications/core.md)

| Resource | Description |
| --- | --- |
| [Application](core/application.md) | An application to deploy |
| [Cluster](core/cluster.md) | A Kubernetes cluster |
| [ClusterMember](core/cluster-member.md) | A machine’s membership in a cluster |
| [Key](core/key.md) | An encrypted credential |
| [KubernetesAccess](core/kubernetes-access.md) | Access to Kubernetes resources |
| [Machine](core/machine.md) | A host in your infrastructure |
| [Registry](core/registry.md) | A source of OCI packages |
| [RetiredMachine](core/retired-machine.md) | A machine withdrawn from the cluster |

## [Networking](../applications/networking.md)

| Resource | Description |
| --- | --- |
| [ClusterAccess](networking/cluster-access.md) | Network access to the cluster |
| [Network](networking/network.md) | A WireGuard network |
| [NetworkMember](networking/network-member.md) | Membership in a WireGuard network |

## [Editor](../applications/editor.md)

| Resource | Description |
| --- | --- |
| [Permission](editor/permission.md) | An Application’s access to Chomage resources through the editor |

## [Updater](../applications/updater.md)

| Resource | Description |
| --- | --- |
| [UpdatePolicy](updater/update-policy.md) | An application update policy |
