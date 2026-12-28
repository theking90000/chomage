# Credentials

A Credential is a secret with a name. Keep the name when the secret changes.

```yaml
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata:
  name: token
spec:
  encrypted: <output of credentials.Seal>
```

The [reconciler](../packages/credentials/credentials.go) maintains only
the [Credential definition](../packages/credentials/crds/credentials.yaml).

A reference contains only the name. The caller supplies the inventory
through [Resources](../packages/resources/README.md) and the recipients
or opener through [Cryptography](cryptography.md).

```text
Write    name + value + recipients ---> Seal ---> spec.encrypted

Read     name + opener ---> Resolve ---> value in memory
                               |
                               +---> get Credential by name
```

```go
ref := credentials.Ref{Name: "token"}
```

- `credentials.Seal(ctx, ref, value, recipients)` returns the string to
  store in `spec.encrypted`. Include a public key whose private key you
  can recover independently.
- `credentials.Resolve(ctx, ref, opener)` reads and opens the current
  value. Clear the returned bytes after use.

Copying the encrypted value to a different name fails on read. To rename
a Credential, seal its value for the new name.

Resolution never writes or caches anything. A missing declaration,
denied read, wrong key or invalid value returns an error and no secret.
The reader keeps its working state and tries again on a later pass.

The owner controls who may publish a new value. Anyone with a public key
can encrypt, so successful decryption alone cannot establish who wrote it.
