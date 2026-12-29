# KubernetesConfiguration

KubernetesConfiguration defines the Kubernetes release, pod and service networks, credentials and control-plane scheduling policy for a Talos cluster. All participating control planes and workers reference the same resource through [TalosConfiguration.spec.kubernetes](../talos.chomage.dev/talos-configuration.md).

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

## spec

| Field | Type | Contract |
| --- | --- | --- |
| `version` | `string` | Required. Talos-compatible Kubernetes release in `major.minor.patch` form. |
| `podSubnets` | `string[]` | Required. One or two pod CIDRs, primary family first. |
| `serviceSubnets` | `string[]` | Required. Service CIDRs matching the number and family order of `podSubnets`. |
| `credentials` | `string` | Required. [Credential](../credentials.chomage.dev/credential.md) name for Kubernetes CA pairs, service account signing key, bootstrap token and encryption key. |
| `allowSchedulingOnControlPlanes` | `boolean` | Defaults to `true`. Setting `false` applies the standard control-plane `NoSchedule` taint. |

## Network constraints

Use canonical network prefixes. Dual-stack configurations require one IPv4 and one IPv6 range in each list. Pod and service ranges must be disjoint from each other, the WireGuard subnet and the machine network.

```text
TalosConfiguration/control --+
                             +--> KubernetesConfiguration/grove-services
TalosConfiguration/worker ---+
```

[API definition](../../../packages/kubernetes/crds/kubernetesconfigurations.yaml)
