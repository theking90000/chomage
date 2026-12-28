# Credentials

A Credential is an encrypted value with a name.
The [reconciler](../packages/credentials/credentials.go) maintains only
the [Credential definition](../packages/credentials/crds/credentials.yaml).

```yaml
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata:
  name: token
spec:
  encrypted: <output of credentials.Seal>
```

The owner publishes the declaration. A reader selects it by name in the
supplied [Resources](../packages/resources/README.md) inventory.
The [Identity](identity.md) parent can supply the reader's age identities.

```go
ref := credentials.Ref{Name: "token"}
```

```text
Seal       name + value ---> Encrypt with recipients ---> spec.encrypted

Resolve    name ---> get Credential ---> Decrypt with identities
                                                 |
                        value <--- check name <--+
```

- `credentials.Seal(ctx, ref, value, recipients...)` takes a value of
  1 byte to 64 KiB and the owner's chosen age recipients. Keep at least
  one matching private key independently recoverable.
- `credentials.WithIdentities(ctx, identities...)` supplies age identities
  to the authorized reader. The derived context retains Resources access.
  Supply no identities to remove inherited decryption access.
- `credentials.Resolve(ctx, ref)` reads the current declaration on each
  call and uses the age identities supplied in the context. Clear
  the returned bytes after use. A failed read, decryption or name check
  returns an error and no value.

The plaintext is the name, one newline byte (LF) and the exact value
bytes. [Cryptography](cryptography.md) encrypts the whole message.
`spec.encrypted` holds the binary age file as standard padded base64.

Copying ciphertext to a different name fails the name check. To rename
a Credential, seal it again under its new name. Inventories that share
a name and decryption key can read the same ciphertext.

Anyone with a public key can encrypt a replacement. Verify the source
of the declaration independently.
