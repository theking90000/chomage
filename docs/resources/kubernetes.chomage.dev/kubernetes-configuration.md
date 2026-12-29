# KubernetesConfiguration

Choose the Kubernetes version and the addresses it can use for your services. Share the same configuration across the cluster's Kubernetes control planes and workers.

```yaml
apiVersion: kubernetes.chomage.dev/v1
kind: KubernetesConfiguration
metadata:
  name: grove-services
spec:
  version: "1.38.0"
  podSubnets: [10.32.0.0/16]
  serviceSubnets: [10.64.0.0/16]
  credentials: grove-kubernetes
  allowSchedulingOnControlPlanes: true
```

| Field | What to supply |
| --- | --- |
| `version` | A Kubernetes release supported by the Talos version, written as three numbers without a leading `v`. |
| `podSubnets` | Address ranges for pods, the units Kubernetes runs. |
| `serviceSubnets` | Address ranges for stable connections to those pods. |
| `credentials` | Name of the [Credential](../credentials.chomage.dev/credential.md) containing the Kubernetes keys and tokens. |
| `allowSchedulingOnControlPlanes` | Defaults to `true`. Keep this enabled if your only server also needs to run ordinary applications. |

Choose separate ranges for pods, services, WireGuard and the machines' existing networks. For both IPv4 and IPv6, put one range of each type in each list, in the same order.

## Shared settings

```text
Control plane --+
                +--> KubernetesConfiguration
Worker ---------+              |
                               v
                    Kubernetes credentials
```

The cluster uses these credentials to identify its members, sign tokens and protect data stored in etcd. Keep the original encryption key with your backups.

[TalosConfiguration](../talos.chomage.dev/talos-configuration.md) · [API definition](../../../packages/kubernetes/crds/kubernetesconfigurations.yaml)
