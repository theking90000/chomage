# Identity

Identity supplies one age private identity to agents that resolve [Credentials](credential.md). In `chomage-k8s`, the identity can be unlocked once for use across the reconciliation run.

```yaml
apiVersion: credentials.chomage.dev/v1
kind: Identity
metadata:
  name: personal
spec:
  encryptionMode: passphrase
  identity: |
    -----BEGIN AGE ENCRYPTED FILE-----
    ...
    -----END AGE ENCRYPTED FILE-----
```

## spec

| Field | Type | Contract |
| --- | --- | --- |
| `encryptionMode` | `string` | Required. `passphrase` or `none`. |
| `identity` | `string` | Required. One age private identity, protected according to `encryptionMode`. |

## Encryption modes

| Mode | Format of `spec.identity` |
| --- | --- |
| `passphrase` | ASCII-armored, passphrase-encrypted age file containing the identity. |
| `none` | Plaintext age identity. Every reader of the resource or its history can use the key. |

```text
Identity/personal
  +--> Credential/cedar-ssh
  +--> Credential/cedar-wireguard
```

Decryption depends on the age recipients of each Credential. Renaming an Identity does not change which payloads it can decrypt.

[API definition](../../../packages/identity/crds/identities.yaml)
