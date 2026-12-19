# Key

Each credential has its own document. The example uses abbreviated ciphertext.

```yaml
apiVersion: chomage.dev/v1
kind: Key
metadata: {name: master}
spec:
  type: age
  encrypted: YWdlLWVuY3J5cHRpb24ub3JnL3Yx...
```

`encrypted` is standard base64 of a binary age file. Managed SSH, WireGuard and age public keys are derived on demand. The SSH host pin for the external Git server is stored separately as `git-host`. Talos CA documents retain the corresponding certificate with its signing key.

| Credential | Who can decrypt it |
|---|---|
| `master` | Master password using age scrypt |
| `operator` | Master identity |
| `machine`, `git-bootstrap`, `git-host`, `recovery-wireguard` and Talos credentials | Master identity |
| `git-reader`, `git-writer`, registry pull credentials and managed WireGuard member keys | Either master or operator |

Flux uses `git-reader`. Bootstrap seeds the separate `git-writer` Secret in the sync namespace. Neither Flux nor the Application controller gets write access to Git. Register the writer as a repository deploy key with write access when enabling a trusted in-cluster editor. The CLI uses `git-bootstrap` for explicit edits and never copies it to Kubernetes.

Only `init` and explicit editors create keys. A topology edit keeps existing ciphertext intact. Use `chomage recovery check` to verify the credentials and derive the SSH public keys. See [recovery](../recovery.md).
