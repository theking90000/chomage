# Identity

An Identity holds one private age key. The distribution on your computer can use it to open [Credentials](credential.md) encrypted for that key.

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

Replace the entire example block with your protected identity. The dots stand for omitted text.

| Field | What to supply |
| --- | --- |
| `encryptionMode` | Use `passphrase` to protect the key. The other accepted value is `none`. |
| `identity` | One age identity. In passphrase mode, use the complete text form of the passphrase-encrypted file, including its header and footer. |

**With `none`, anyone who can read the file, repository history or inventory can use the private key.**

## When asked for a passphrase

Enter the passphrase to unlock this identity for the current run. Press Enter to skip it and continue with any other identities. A wrong passphrase blocks the work that depends on unlocking identities.

If `CHOMAGE_IDENTITY_personal` is set, Chomage uses its value instead of asking. The part after `CHOMAGE_IDENTITY_` must match the name exactly. An empty value skips the identity.

The in-cluster distribution does not prompt for passphrases. See [Operator](../operator.chomage.dev/operator.md) for its optional key.

[Access and backups](../../guides/access.md) · [API definition](../../../packages/identity/crds/identities.yaml)
