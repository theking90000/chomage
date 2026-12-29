# Credential

Credential stores a single age-encrypted payload under a name. The referencing field determines the expected plaintext format. A consumer needs both read access to the resource and an age identity matching a recipient.

```yaml
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata:
  name: node01-wireguard
spec:
  encrypted: "<base64 of the binary age file>"
```

## spec

| Field | Type | Contract |
| --- | --- | --- |
| `encrypted` | `string` | Required. Standard padded base64 encoding of a binary age file, on one line. |

## Payload by reference

| Reference | Decrypted value |
| --- | --- |
| [Machine](../chomage.dev/machine.md) `provisioning.ssh.key` | SSH private key |
| [NetworkMember](../networking.chomage.dev/network-member.md) `key` | Base64-encoded WireGuard private key |
| [Cluster](../chomage.dev/cluster.md) `secret`, `trustdToken`, `talosCA` | Separate credentials for the cluster secret, trustd token and Talos CA pair |
| [EtcdConfiguration](../etcd.chomage.dev/etcd-configuration.md) `ca` | etcd CA pair |
| [KubernetesConfiguration](../kubernetes.chomage.dev/kubernetes-configuration.md) `credentials` | Kubernetes CA pairs, service account signing key, bootstrap token and encryption key |
| [Domain](../../applications/dns/domain.md) `credentials` | DNS provider environment variables as a YAML map of strings |
| [Operator chart](../packages.chomage.dev/package.md) `identity.credential` | One age private identity |

An [Identity](identity.md) can decrypt multiple Credentials. The recipient list is part of the encrypted payload.

[API definition](../../../packages/credentials/crds/credentials.yaml)
