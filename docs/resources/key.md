# Key

A `Key` holds one recoverable identity or secret. Protected `chomage init` creates a YAML stream in `keys.yaml`. The filename, directory and document order are up to you. Keep the names and generated fields intact. Any missing, duplicated or substituted identity blocks unlock.

## Shape

This illustration omits credential bytes. Let the CLI generate real keys.

```yaml
apiVersion: chomage.dev/v1
kind: Key
metadata:
  name: machine
spec:
  publicKey: ssh-ed25519 <public key for Debian>
  encrypted: |
    -----BEGIN AGE ENCRYPTED FILE-----
    <armored data>
    -----END AGE ENCRYPTED FILE-----
---
apiVersion: chomage.dev/v1
kind: Key
metadata:
  name: talos-ca
spec:
  encrypted: |
    -----BEGIN AGE ENCRYPTED FILE-----
    <armored data>
    -----END AGE ENCRYPTED FILE-----
```

| Name | Function | When created |
|---|---|---|
| `recovery` | Master-password or age protected inventory of the exact key set, wrapping material and trust pins | Init, then updated with the protected state |
| `machine` | Register its Ed25519 public key on the fresh Debian guest | Init |
| `publisher` | Allow pushes to this instance's `main` branch | Managed Git setup |
| `flux` | Grant read-only access to this instance | Git setup |
| `dashboard` | Grant separate repository write access only for approved web edits | Optional at init |
| `sops` | Public age recipient and its encrypted private identity | Init |
| `talos-ca`, `etcd-ca`, `kubernetes-ca`, `kubernetes-aggregator-ca`, `kubernetes-service-account` | Native certificate issuers and service account signing key | Init |
| `cluster-id`, `cluster-secret`, `bootstrap-token`, `trustd-token`, `secretbox-encryption-secret` or `aescbc-encryption-secret` | Remaining native Talos cluster secrets | Init |
| `talos-client`, `kubernetes-client` | Client certificate, private key, trust chain and endpoint for each native tool | Explicit creation or publication. For a handwritten standalone Machine, session clients can be issued in memory. |
| `wireguard-operator` | Portable administrative peer, independent of the guests | Tunnel enrollment |
| `wireguard-<uuid>` | Private peer identity assigned to one declared machine | Each Tunnel member's enrollment |

Only SSH, SOPS and WireGuard identities expose `spec.publicKey`. Copy the complete SSH public line to the indicated service. Keep the private instance repository access-controlled. A reader can see public inventory and attempt offline password guesses.

## Reading and changing keys

Run `chomage recovery check` to authenticate the entire set. A changed role, public key, cluster or ciphertext fails validation. Unchanged identities keep their exact ciphertext as the inventory grows. New documents are placed with the group containing `recovery`. Moving a document preserves its identity.

The password unlocks recovery independently of any local key files. [Client access and recovery](../recovery.md) explain what can be reconstructed and the trust required in Git history. Flux removes these documents before application delivery. The dashboard withholds the whole file containing a Key from its editor, including adjacent resources. Keep editable application documents in separate files.
