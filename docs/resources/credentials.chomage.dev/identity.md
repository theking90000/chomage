# Identity

Identity supplies one age private identity for decrypting [Credentials](credential.md). In `chomage-k8s`, the identity can be unlocked once for use across the reconciliation run.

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

`credentials.chomage.dev/v1` · Cluster scope · `identities`

| Field | Type | Contract |
| --- | --- | --- |
| `encryptionMode` | string | Declares the existing format of `spec.identity`. Changing this field never encrypts or rewrites the key. Required · `passphrase`, `none` |
| `identity` | string | One age private identity in the declared format. Required · min length `1` · max length `65536` |

## Encryption modes

| Mode | Format of `spec.identity` |
| --- | --- |
| `passphrase` | An ASCII-armored age file already encrypted with a passphrase using age’s scrypt recipient. Chomage uses the supplied passphrase to decrypt it. |
| `none` | Chomage reads the age identity as plaintext. Every reader of the resource or its history can use the key. |

```text
Identity/personal
  +--> Credential/node01-ssh
  +--> Credential/node01-wireguard
```

Decryption depends on the age recipients of each Credential. Renaming an Identity does not change which payloads it can decrypt.

[API definition](../../../packages/identity/crds/identities.yaml)
