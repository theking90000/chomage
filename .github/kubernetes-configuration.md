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
  podSubnets: [10.244.0.0/16]
  serviceSubnets: [10.96.0.0/12]
  credentials: harbor-kubernetes
```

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
ranges. The [enrollment proposal](talos-enrollment.md#kubernetes-api-endpoints)
covers checks against machine networks and the final API addresses.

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
still needs to bind the node address and supply the private host records
before applying it.

Access to a running cluster is separate. An authorized caller can request
the [admin kubeconfig](https://docs.siderolabs.com/talos/v1.15/reference/cli#talosctl-kubeconfig)
through the proposed Talos client operation on a control plane. The
Kubernetes library can build a client from explicitly supplied kubeconfig
bytes. Keep the credentials in memory. KubePrism listens on the node's
loopback interface. An external Chomage client dials the derived control
plane IPs over WireGuard, verifies the shared TLS name
[`kubernetes.default.svc`](https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/infrastructure/bootstrap/instance/endpoint.go)
against the Kubernetes CA and can try another server on connection failure.
Require [ingress to TCP 6443](talos-enrollment.md#control-plane-ingress)
on each candidate. The Resources kubeconfig continues to select the
declaration inventory.
