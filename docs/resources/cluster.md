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
| `spec.syncNamespace` | string | No | Namespace for instance synchronization and Git credentials. Defaults to `chomage-sync`. |
| `spec.workloadNamespace` | string | No | Namespace for instance declarations, chart sources, HelmReleases and installer accounts. Each application runs in its own [namespace](application.md#workload-identity). Defaults to `chomage-apps`. |
| `spec.operator` | object | No | Settings for the Chomage operator. |
| `spec.operator.selfUpdate` | boolean | No | Defaults to `false`. When enabled and authorized by bootstrap, the operator can update the existing platform source to the digest declared in Git. |

Version pins constrain installation and verification. Changing a version does not schedule an upgrade.

Namespace names must be distinct, nonempty and follow the [resource naming rules](README.md#document-fields). Reserved names are `default`, `flux-system`, `chomage-crds`, `chomage-system`, `chomage-editor` and any name starting with `kube-`.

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
