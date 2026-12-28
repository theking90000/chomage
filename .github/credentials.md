# Credentials

A Credential is a secret with a name. Keep the name when the secret changes.

```yaml
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata:
  namespace: example
  name: token
spec:
  encrypted: <output of credentials.Seal>
```

The [reconciler](../packages/credentials/credentials.go) maintains only
the [Credential definition](../packages/credentials/crds/credentials.yaml).
The owner writes the encrypted value. The reader chooses a name and
supplies its own decryption key.

```text
Write once per change

  value + public keys + reference ---> Seal ---> spec.encrypted

Read on each pass

  reference ---> get Credential ---+
  decryption key ------------------+---> Resolve ---> value in memory
```

## One reference, two operations

```go
ref := credentials.Ref{Scope: "home", Namespace: "example", Name: "token"}
```

The scope is a stable name chosen by the caller. Keep it with the
reference so the same declaration works after a rebuild. The encrypted
value is bound to all three names. Copying it to a different reference
fails.

- `credentials.Seal(ctx, ref, value, recipients...)` returns the exact
  string to store in `spec.encrypted`. Include a public key whose private
  key you can recover independently.
- `credentials.Resolve(ctx, ref, opener)` reads that one Credential
  from [Resources](../packages/resources/README.md) and opens it with
  the supplied [Cryptography](cryptography.md) handle. Allow
  `ref.Binding()` when preparing the handle. Clear the returned bytes
  after use.

Resolution never writes or caches anything. A missing declaration,
denied read, wrong key or invalid value returns an error and no secret.
The reader keeps its working state and tries again on a later pass.

The owner controls who may publish a new value. Anyone with a public key
can encrypt, so successful decryption alone cannot establish who wrote it.
