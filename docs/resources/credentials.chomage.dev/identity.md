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

## Protecting access

```text
Passphrase --> Identity --> Credential
```

Keep your passphrase and a recoverable copy of your identity somewhere you can reach independently of the cluster. A new identity cannot unlock credentials encrypted only for the original key.

[API definition](../../../packages/identity/crds/identities.yaml)
