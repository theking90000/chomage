# KubernetesConfiguration

The [Kubernetes package](../packages/kubernetes/kubernetes.go) maintains
one cluster-scoped [definition](../packages/kubernetes/crds/kubernetesconfigurations.yaml)
in Resources. The operator declares the settings that control planes
and workers must agree on before the first Kubernetes API server can answer.

## Declaration

```yaml
apiVersion: kubernetes.chomage.dev/v1
kind: KubernetesConfiguration
metadata:
  name: production
spec:
  version: "1.38.0"
  allowSchedulingOnControlPlanes: true
  podSubnets: [10.244.0.0/16]
  serviceSubnets: [10.96.0.0/12]
  credentials: harbor-kubernetes
```

`allowSchedulingOnControlPlanes` defaults to `true`, including for existing
declarations. Set it to `false` to have Talos maintain the
`node-role.kubernetes.io/control-plane:NoSchedule` taint. Enrollment updates
the native configuration on installed control planes. The Chomage operator
tolerates this taint in either mode.

The [TalosConfiguration](talos-configuration.md#configuration-references)
selects both `Cluster/harbor` and `KubernetesConfiguration/production`.
Use the Cluster name for the native [KubeClusterConfig](https://docs.siderolabs.com/talos/v1.15/reference/configuration/kubernetes/kubeclusterconfig).
The version selects the Kubernetes component images for a supported
Talos release. Pod and service ranges must be disjoint from one another
and from the machine and WireGuard networks.

`kubernetes.Current(ctx, name)` reads the settings, Credential name and
revision without decrypting the bundle. Use a release in `major.minor.patch`
form supported by Talos 1.15. Supply one CIDR per address family, in the
same order in both lists. The reader rejects overlapping pod and service
ranges. [Enrollment](talos-enrollment.md#kubernetes-api-endpoints)
checks the WireGuard subnet and uplink and computes the final API addresses.

## One Credential per Kubernetes cluster

`spec.credentials` names one [Credential](credentials.md) for the cluster.
Generate the material once and encrypt the Kubernetes subset of the
[Talos 1.15 secrets bundle](https://github.com/siderolabs/talos/blob/v1.15.0/pkg/machinery/config/generate/secrets/bundle.go#L342-L433)
as a single YAML document. The paths below use the native nested keys.
The [Talos identity](cluster.md) and [etcd CA](etcd-configuration.md)
stay in their own Credentials.

| Path in the encrypted YAML | Purpose | Worker receives |
|---|---|---|
| `certs.k8s` | Kubernetes API CA certificate and signing key | Certificate only |
| `certs.k8saggregator` | Aggregation layer CA certificate and signing key | Nothing |
| `certs.k8sserviceaccount.key` | [Signs service account tokens](https://docs.siderolabs.com/talos/v1.15/reference/configuration/kubernetes/kubeserviceaccountconfig) | Nothing |
| `secrets.bootstraptoken` | [Authenticates a kubelet requesting its first certificate](https://kubernetes.io/docs/reference/access-authn-authz/kubelet-tls-bootstrapping/) | Token |
| `secrets.secretboxencryptionsecret` | [Encrypts Kubernetes Secrets in etcd](https://docs.siderolabs.com/talos/v1.15/reference/configuration/kubernetes/kubeetcdencryptionconfig) | Nothing |

CA pairs contain `crt` and `key`. Certificates and private keys use the
bundle's base64-encoded PEM format. Preserve the two `secrets` values
as text. The signing key, kubelet bootstrap token and encryption key are
independently generated, declarative inputs. They cannot be recovered
from the Kubernetes CA. Preserve the bundle and its decryption identity
independently of the cluster. A new key cannot decrypt existing Secrets.

`talos.Current` resolves the bundle with `credentials.Resolve(ctx, ref)`.
Anyone able to render a worker can decrypt the entire bundle. Only a
trusted renderer should have that access. Validate the complete bundle,
send each machine only its role's settings and clear the plaintext after
use. Missing or invalid material blocks rendering. Reconciliation never
generates replacements.

## Rendering and access

The [renderer](../packages/talos/components.go)
uses the [Talos generator's role split](https://github.com/siderolabs/talos/blob/v1.15.0/pkg/machinery/config/generate/kubernetes.go)
for the cluster, network, kubelet, node, KubePrism and API trust documents. Control
planes also receive the API server, controller manager, scheduler, signing
and encryption settings. The base configuration uses
`https://api.chomage.invalid:6443`. [Enrollment](talos-enrollment.md#machine-configuration)
binds the node address and supplies the private host records
before applying it.

## Connect to the managed cluster

```go
client, err := kubernetes.ClientFromContext(ctx)
if err != nil {
    return err
}
defer client.Close()
```

The [dynamic client](../packages/kubernetes/client.go) uses the Resources
inventory and age identities already supplied to the pass. It discovers
one Kubernetes cluster from [control plane enrollments](../packages/talosenrollment/kubernetes.go)
and uses [`network.ClientFromContext`](network.md#userspace-connections)
for the member named by [`Cluster.spec.accessFrom`](cluster.md).
An ambiguous cluster or missing route stops construction.
`resources.ClientFromContext(ctx)` continues to address the inventory.

The caller needs decryption access to the management member's key and
the Kubernetes bundle. The [temporary certificate](../packages/talos/kubernetes.go)
grants [full Kubernetes administration](https://kubernetes.io/docs/reference/access-authn-authz/authorization/#the-system-masters-group)
for at most ten minutes, bounded by the CA expiry. No local kubeconfig
or Talos API connection is needed.

Each new connection tries the enrolled WireGuard addresses on TCP 6443,
verifying `kubernetes.default.svc` against the Kubernetes CA. Failover
happens before the request is sent. A certificate mismatch stops the
connection. Close the client when finished. Cancellation and certificate
expiry also close its connections. The shared WireGuard device remains
available to other clients and later rounds.
