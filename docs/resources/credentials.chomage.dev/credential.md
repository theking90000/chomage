# Credential

A Credential holds one encrypted value. Other resources use its name so the private value can stay out of their settings.

```yaml
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata:
  name: cedar-wireguard
spec:
  encrypted: "<base64 of the binary age file>"
```

The text in angle brackets is a placeholder. Never paste the original private key there.

| Field | What to supply |
| --- | --- |
| `encrypted` | Encrypt the value with age for the intended recipients. Encode the resulting binary file as standard padded base64 on a single line. |

Age is the encryption tool. Base64 only turns the encrypted file into text. Chomage accepts up to 128 KiB of original data and 256 KiB of encrypted data.

## What goes inside?

| Used by | Value before encryption |
| --- | --- |
| [Machine](../chomage.dev/machine.md) | SSH private key |
| [NetworkMember](../networking.chomage.dev/network-member.md) | WireGuard private key |
| [Cluster](../chomage.dev/cluster.md) | Separate values for the cluster secret, trust token and Talos certificate authority |
| [EtcdConfiguration](../etcd.chomage.dev/etcd-configuration.md) | etcd certificate authority and signing key |
| [KubernetesConfiguration](../kubernetes.chomage.dev/kubernetes-configuration.md) | Kubernetes part of the Talos secrets bundle |
| [Operator](../operator.chomage.dev/operator.md) | One age private identity, if supplied |

Your computer needs an [Identity](identity.md) that can unlock the value. Keep a recoverable copy of that identity before relying on the encrypted file.

[Access and backups](../../guides/access.md) · [API definition](../../../packages/credentials/crds/credentials.yaml)
