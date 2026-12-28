# KubernetesConfiguration

Proposed contract. The Kubernetes package maintains one cluster-scoped
definition in [Resources](../packages/resources/README.md). The operator
declares the settings that control planes and workers must agree on before
the first Kubernetes API server can answer.

## Declaration

```yaml
apiVersion: kubernetes.chomage.dev/v1
kind: KubernetesConfiguration
metadata:
  name: production
spec:
  version: "1.38.0"
  endpoint: https://10.68.0.1:6443
  podSubnets: [10.244.0.0/16]
  serviceSubnets: [10.96.0.0/12]
  ca: harbor-kubernetes-ca
  aggregatorCA: harbor-aggregator-ca
  serviceAccountKey: harbor-service-account
  bootstrapToken: harbor-kubelet-token
  secretboxEncryptionSecret: harbor-secretbox
```

The [TalosConfiguration](talos-configuration.md#proposed-configuration-references)
selects both `Cluster/harbor` and `KubernetesConfiguration/production`.
Use the Cluster name for the native [KubeClusterConfig](https://docs.siderolabs.com/talos/v1.15/reference/configuration/kubernetes/kubeclusterconfig).
The version selects the Kubernetes component images for a supported
Talos release. Pod and service ranges must be disjoint from one another
and from the machine and WireGuard networks.

The example uses a single control plane's WireGuard IP. For HA, supply a
stable HTTPS endpoint reachable by all nodes even when one member is down.
The operator supplies any DNS or load balancing it needs. The API server
certificate must cover the endpoint host. Declaring the endpoint lets
`talos.Current` render the first worker without listing enrollments,
contacting the endpoint or waiting for a control plane.

## Credentials and roles

Each field below names a separate [Credential](credentials.md). The values
follow the [Talos 1.15 secrets bundle](https://github.com/siderolabs/talos/blob/v1.15.0/pkg/machinery/config/generate/secrets/bundle.go#L342-L389).
CA pairs use the `crt` and `key` fields. The service account key uses
`key` alone. These fields contain base64-encoded PEM. The last two
Credentials contain the respective scalar values as text.

| Field | Bundle value | Control plane receives | Worker receives |
|---|---|---|---|
| `ca` | `certs.k8s` | API CA pair | Public certificate |
| `aggregatorCA` | `certs.k8saggregator` | Aggregation CA pair | None |
| `serviceAccountKey` | `certs.k8sserviceaccount` | Signing key | None |
| `bootstrapToken` | `secrets.bootstraptoken` | Kubelet bootstrap token | Kubelet bootstrap token |
| `secretboxEncryptionSecret` | `secrets.secretboxencryptionsecret` | Secret encryption key | None |

The kubelet token is independent of the Talos trustd token and the
operation that initializes etcd. The [encryption key](https://docs.siderolabs.com/talos/v1.15/reference/configuration/kubernetes/kubeetcdencryptionconfig)
protects Kubernetes Secrets stored in etcd. Preserve it with the other
recovery material. Recreating a lost key cannot recover encrypted data.

## Rendering and access

The configuration reader returns settings and references. `talos.Current`
uses the [Talos generator's role split](https://github.com/siderolabs/talos/blob/v1.15.0/pkg/machinery/config/generate/kubernetes.go)
for the cluster, network, kubelet, node and API trust documents. Control
planes also receive the API server, controller manager, scheduler, signing
and encryption settings. [TalosEnrollment](talos-enrollment.md#proposed-control-plane-and-worker-updates)
supplies the node address and writes the combined configuration.

Access to a running cluster is separate. An authorized caller can request
the [admin kubeconfig](https://docs.siderolabs.com/talos/v1.15/reference/cli#talosctl-kubeconfig)
through the proposed Talos client operation on a control plane. The
Kubernetes library can build a client from explicitly supplied kubeconfig
bytes and a WireGuard route. Keep the credentials in memory. The client
member needs [ingress to TCP 6443](talos-enrollment.md#control-plane-ingress).
The Resources kubeconfig continues to select the declaration inventory.
