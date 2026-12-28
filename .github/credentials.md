# Credentials

A Credential is an encrypted value with a name. The [reconciler](../packages/credentials/credentials.go)
maintains only the [Credential definition](../packages/credentials/crds/credentials.yaml).

Encrypt the exact bytes the consumer expects. Store the binary age file
as standard padded base64 in `spec.encrypted`.

```sh
age -r "$RECIPIENT" < value | base64 -w0
```

```yaml
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata:
  name: token
spec:
  encrypted: <base64 output>
```

The name selects the resource in [Resources](../packages/resources/README.md).
Renaming it leaves the encrypted value unchanged. Keep a matching private
identity independently recoverable and verify the source of the declaration.

The [Identity](identity.md) parent supplies age identities through
`credentials.WithIdentities(ctx, identities...)`. Supplying none removes
inherited decryption access.

`credentials.Resolve(ctx, ref)` reads the current declaration and returns
the exact plaintext, including any trailing newline. The caller interprets
the bytes and clears them after use. [Cryptography](cryptography.md) limits
plaintext to 128 KiB and ciphertext to 256 KiB.
