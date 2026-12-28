# Identity

An Identity supplies one age private identity to a subtree. A
[Credential](credentials.md) holds a value encrypted for one or more age
recipients. The Identity name selects a passphrase. The Credential name
selects an encrypted value.

```text
Resources
  Group
    Git
    Machine
    Credentials
    Talos
    Identity
      Group
        Network
        TalosEnrollment
```

In `chomage-k8s`, Git publishes the declarations. Identity maintains the
[Identity definition](../packages/identity/crds/identities.yaml) and reads
all Identity objects on each pass. It supplies the complete set of unlocked
identities to its child through `credentials.WithIdentities`. An empty set
gives the child no decryption access. Git, Machine, Credentials and the
[Talos reconciler](talos.md#resource-definitions) retain their original
context. Network uses its identities to derive the public
keys in [member views](network.md). [TalosEnrollment](talos-enrollment.md)
receives the same context. Maintaining its definition needs no keys.
Host reconciliation uses those identities to resolve the selected
configuration, issue a Talos client certificate and open the private route.

## Passphrase

Encrypt an existing age identity file with `age -p -a`. Use a strong,
unique passphrase and keep independent recovery material. Put the complete
armored output in `spec.identity`.

```yaml
apiVersion: credentials.chomage.dev/v1
kind: Identity
metadata:
  name: operator
spec:
  encryptionMode: passphrase
  identity: |
    -----BEGIN AGE ENCRYPTED FILE-----
    ...
    -----END AGE ENCRYPTED FILE-----
```

Identity reads `CHOMAGE_IDENTITY_operator` if set. The suffix is the exact
resource name. Otherwise it prompts on standard error and reads one line
from standard input with terminal echo disabled. The environment variable
is visible to the whole process. The reader accepts age's scrypt work
factor up to 2^18.

Press Enter or set the variable to an empty string to skip an identity.
The child runs with the remaining identities, even if none are available.
The reconciler remembers skips and unlocked identities for the current run.
It checks each object's UID and resource version again after unlocking and
before passing access to the child. A changed or removed object loses its
cached decision. A wrong nonempty passphrase still blocks the child.

## Plaintext

**Plaintext exposes the private key.** With `encryptionMode: none`,
`spec.identity` contains an unencrypted age identity. Every reader of the repository, its
history or the shared inventory can use it to decrypt matching Credentials.
The execution tree does not isolate processes or restrict inventory access.
