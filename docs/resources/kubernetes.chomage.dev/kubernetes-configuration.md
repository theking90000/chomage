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

## What belongs in the credential?

Keep these entries from the Talos secrets bundle together in one YAML document, preserving the original nesting under `certs` and `secrets`.

- `certs.k8s` and `certs.k8saggregator` each contain a certificate and signing key.
- `certs.k8sserviceaccount.key` signs service account tokens.
- `secrets.bootstraptoken` lets new nodes join.
- `secrets.secretboxencryptionsecret` protects Kubernetes Secrets stored in etcd.

Keep the Talos and etcd authorities in their own Credentials. Preserve the original encryption key with your recovery material. A new key cannot read old backups encrypted with the previous one.

[TalosConfiguration](../talos.chomage.dev/talos-configuration.md) · [API definition](../../../packages/kubernetes/crds/kubernetesconfigurations.yaml)
