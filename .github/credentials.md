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

## Delivery to annotated Secret keys

A Kubernetes Secret requests a value with an annotation such as
`credentials.chomage.dev/token: api-token`. [Secrets](../packages/secrets/secrets.go)
compares `data.token` with the resolved Credential on each pass. Removing
the annotation stops that comparison and leaves the key in place.

When a lookup fails because the Credential is missing, invalid or unreadable,
Secrets reports `Blocked` and preserves the key. If data exists, the result names the
Secret and key and warns that the data may be stale. Another agent may
have delivered those bytes, so their presence alone cannot establish
freshness or ownership. A successful comparison clears the warning.
Deleting a Credential does not revoke a delivered value.

Bootstrap and the operator can have different age identities. With no
identities loaded, `credentials.Resolve` skips the inventory lookup. Even a
missing Credential then counts as an identity mismatch.

Without a matching identity, Secrets reports `Unknown` for an unfilled key,
including the `{}` placeholder in a Docker pull Secret. A filled key still
permits `Converged` with a warning in the result message, so another agent
with the matching identity can verify the value.
