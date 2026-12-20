# Cluster

A Cluster defines the Git source, component versions and platform settings for one Kubernetes cluster. Each instance has exactly one Cluster. Its `metadata.name` names the instance.

## Spec

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `spec.repository` | string | Yes | Canonical SSH URL of the private instance repository, in the form `ssh://git@host[:port]/path`. The branch is always `main`. |
| `spec.talos` | string | Yes | Talos Linux version for the nodes, in `vX.Y.Z` form. |
| `spec.kubernetes` | string | Yes | Kubernetes version for the cluster, in `vX.Y.Z` form. |
| `spec.flux` | string | Yes | Flux distribution version, in `vX.Y.Z` form. |
| `spec.network` | string | For installation or with multiple networks | Name of the management [Network](network.md) for node addresses, control plane traffic and recovery. Installation requires an explicit selection even with a single network. |
| `spec.registry` | string | No | [Registry](registry.md) used for initial platform release discovery. Each Application selects its own registry. Excludes `spec.charts`. |
| `spec.charts` | string | No | Direct `oci://` or `https://` chart repository URL without credentials, query or fragment. Available only without `spec.registry` or a platform package. |
| `spec.operator` | object | No | Settings for the Chomage operator. |
| `spec.operator.selfUpdate` | boolean | No | Defaults to `false`. When enabled and authorized by bootstrap, the operator can update the existing platform source to the digest declared in Git. |
| `spec.updater.platform` | boolean | No | Defaults to `false`. Bootstrap can authorize the [updater](update-policy.md) to publish a new platform pin through the editor. Deployment requires separate operator delegation or bootstrap. |

Version pins constrain installation and verification. Changing a version does not schedule an upgrade.

Bootstrap keeps instance synchronization and platform sources in `chomage-sync`. Flux applies declarations in `chomage-apps`, where the operator manages HelmReleases. Each [Application](application.md#workload-identity) runs in its own namespace.

The historical object `spec.trust` is rejected even when empty. Bootstrap derives CA fingerprints from the signers and reads the cluster identity from Kubernetes.

## Example

```yaml
apiVersion: chomage.dev/v1
kind: Cluster
metadata:
  name: workshop
spec:
  repository: ssh://git@git.example.org/team/workshop.git
  registry: chomage
  network: backbone
  talos: v1.14.8
  kubernetes: v1.37.1
  flux: v2.10.2
```
