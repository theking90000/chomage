# Cluster

A Cluster represents the Kubernetes cluster that runs your [Applications](application.md). Each Chomage instance has one Cluster.

[ClusterMembers](cluster-member.md) determine which machines form the cluster. The nodes communicate over the management [Network](network.md). The CLI uses the same network to reach the control plane.

When you run `chomage`, the CLI sets up the cluster and configures Flux to keep it in sync with the `main` branch of your private repository.

## Example

The cluster’s name, `workshop`, also identifies the instance.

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

## [Spec](../../applications/chomage/crds/clusters.yaml)

The CLI uses the declared Talos, Kubernetes and Flux versions for installation and verification. Changing a version does not schedule an upgrade.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `repository` | string | Yes | SSH URL of the private repository, in the form `ssh://git@host[:port]/path`. |
| `talos` | string | Yes | Talos Linux version. |
| `kubernetes` | string | Yes | Kubernetes version. |
| `flux` | string | Yes | Flux distribution version. |
| `network` | string | For installation or with multiple networks | Name of the management Network. |
| `registry` | string | No | [Registry](registry.md) where `chomage create registry` looks for the first Chomage release. |
| `charts` | string | No | Direct `oci://` or `https://` chart repository URL. Only available without `registry` or a platform package. |
| `updater.platform` | boolean | No | Allow the updater to request changes to the Chomage version and digest in Git. Defaults to `false`. |
| `operator.selfUpdate` | boolean | No | Allow the operator to deploy the Chomage release selected in Git. Defaults to `false`. |

Run `chomage` to grant or revoke either [platform update permission](update-policy.md#platform-authority).
