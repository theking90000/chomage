# GitSync

Use GitSync to have Flux fetch a branch over SSH and apply manifests from the repository root. Only **chomage-operator** manages this cluster-scoped resource. Install the [Operator](../operator.chomage.dev/operator.md) first. Create the initial GitSync and any referenced Credential in the cluster through a trusted channel. A repository cannot start its own first sync.

```yaml
apiVersion: git.chomage.dev/v1
kind: GitSync
metadata:
  name: prod-sync
spec:
  url: ssh://git@example.org/team/prod.git
  branch: main
  interval: 5m
  credentials: prod-deploy
```

## spec

| Field | Contract |
| --- | --- |
| `url` | Required SSH URL with the `ssh://` scheme. |
| `branch` | Required branch name to follow. |
| `interval` | Positive duration such as `30s` or `5m` for fetching, applying and retrying failed applications. |
| `credentials` | Optional [Credential](../credentials.chomage.dev/credential.md) name. Omitting it leaves Flux without an SSH Secret. Most SSH servers require authentication. |

## SSH access

Use a read-only deploy key and verify the host key independently. Encrypt a YAML mapping with the following fields for the age identity mounted by the operator. Store only the encrypted Credential in Git.

```yaml
identity: |
  -----BEGIN OPENSSH PRIVATE KEY-----
  ...
  -----END OPENSSH PRIVATE KEY-----
known_hosts: |
  example.org ssh-ed25519 <verified-public-key>
```

Include a `password` string for a passphrase-protected key. The operator decrypts the mapping into a Kubernetes Secret in `flux-system`. Restrict access to Secrets and write access to GitSync and the tracked branch. Writers can influence which manifests Flux applies.

## When the identity is unavailable

Only declarations with `spec.credentials` require a working operator identity. If the key is missing, invalid or unable to decrypt the Credential, Chomage blocks that declaration and retries on a later pass. Other GitSync declarations without credentials can still create their Flux resources. Their SSH access depends on the server and Flux configuration.

Check that `Operator.spec.identity` selects the right age key and that the deploy Credential was encrypted for it. Losing access to the age key does not revoke a previously published SSH Secret. To revoke repository access, remove the deploy key at the Git provider.

## Progress and retries

The operator creates a Flux GitRepository and Kustomization named `prod-sync` in `flux-system`. Check their conditions to see the fetched revision and any apply errors.

```sh
kubectl -n flux-system describe gitrepository prod-sync
kubectl -n flux-system describe kustomization prod-sync
```

If a manifest needs a CRD that is missing, the application can fail. Flux retries at the configured interval while Chomage continues reconciling other resources. Ensure the missing CRD can be installed independently. Flux does not wait for workload health, force replacements or prune resources removed from Git.

[API definition](../../../packages/git-sync/crds/gitsyncs.yaml)
