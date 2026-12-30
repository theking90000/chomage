# KubernetesConfiguration

KubernetesConfiguration defines the Kubernetes release, pod and service networks, credentials and control-plane scheduling policy for a Talos cluster. All participating control planes and workers reference the same resource through [TalosConfiguration.spec.kubernetes](../talos.chomage.dev/talos-configuration.md).

```yaml
apiVersion: kubernetes.chomage.dev/v1
kind: KubernetesConfiguration
metadata:
  name: prod-services
spec:
  version: "1.38.0"
  podSubnets: [10.244.0.0/16]
  serviceSubnets: [10.96.0.0/12]
  credentials: prod-kubernetes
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
                             +--> KubernetesConfiguration/prod-services
TalosConfiguration/worker ---+
```

## Kubelet serving certificates

On control planes and workers, `chomage-k8s` enables
`KubeletConfig.config.serverTLSBootstrap` and repairs drift on each run.
The kubelet uses its client credentials to request a certificate for
HTTPS on TCP 10250. It can run pods while the request is pending.

The in-cluster operator watches native `kubernetes.io/kubelet-serving`
requests and approves initial issuance and renewals. Kubernetes signs
the certificate and the kubelet installs it. No Chomage signing key or
additional configuration field is needed.

For an existing cluster, upgrade the operator and sync the cluster
inventory through [GitSync](../git.chomage.dev/git-sync.md). Then run
the updated `chomage-k8s` against the cluster repository to apply the
setting to installed machines. Upgrading the operator alone leaves the
Talos configuration unchanged.

```sh
kubectl get csr --field-selector=spec.signerName=kubernetes.io/kubelet-serving
kubectl get nodes -o wide
```

If a request stays pending, compare the authenticated node name and
requested addresses with the live Node and the cluster's
[TalosEnrollment](../talos.chomage.dev/talos-enrollment.md).
The machine needs a unique enrollment selecting a Kubernetes-enabled
TalosConfiguration. Its NetworkMember must have a unique IPv4 address on
the management network. The certificate must request exactly this IP and
may include the machine name as its only DNS name. Missing or ambiguous
declarations leave the request pending. Keep the operator and inventory
available for renewals. Without the operator, arrange separate approval.

Restrict writes to the cluster inventory. The operator reads live
declarations, and removing a file from Git alone leaves the corresponding
cluster resource in place. Retire obsolete declarations in the cluster too.

[API definition](../../../packages/kubernetes/crds/kubernetesconfigurations.yaml)
