# GitSync

Use GitSync to have Flux fetch a branch over SSH and apply manifests from the repository root.

Commit the GitSync and any referenced encrypted Credential to the inventory used by `chomage-k8s` (default `HEAD`). Include the [operator package](../packages.chomage.dev/package.md) or install it separately. The workstation waits for Kubernetes to serve the required APIs, copies the named Credential without decrypting it, then publishes the GitSync. A missing referenced Credential in the local inventory blocks publication.

The workstation updates only objects it published and leaves them in place if removed from the checkout. Convergence confirms publication. Check the Flux resources below to verify that **chomage-operator** reconciled the GitSync and Flux applied the revision.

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

`git.chomage.dev/v1` · Cluster scope · `gitsyncs`

| Field | Type | Contract |
| --- | --- | --- |
| `url` | string | SSH URL with the `ssh://` scheme. Required · pattern `^ssh://([^@/:[:space:]]+@)?(\[[0-9a-fA-F:]+\]\|[^@/:[:space:]]+)(:[0-9]+)?/[^[:space:]]+$` |
| `branch` | string | Branch name to follow. Required · pattern `^[^[:space:]]+$` |
| `interval` | string | Positive duration such as `30s` or `5m` for fetching, applying and retrying failed applications. Required · pattern `^([0-9]+(\.[0-9]+)?(ms\|s\|m\|h))+$` |
| `credentials` | string | [Credential](../credentials.chomage.dev/credential.md) name. Omitting it leaves Flux without an SSH Secret. Most SSH servers require authentication. Optional · min length `1` · max length `253` |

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

With no identity configured, GitSync can still publish declarations without credentials. A declaration referencing a Credential needs a matching age identity. If the chart requests a key, Kubernetes waits for the Secret key before starting the Pod. An invalid mounted key blocks GitSync and Secret reconciliation until a valid key is projected. Flux and package reconciliation continue independently.

Check that `Package.spec.values.identity.credential` selects the right age key and that the deploy Credential was encrypted for it. Losing access to the age key does not revoke a previously published SSH Secret. To revoke repository access, remove the deploy key at the Git provider.

## Progress and retries

The operator creates a Flux GitRepository and Kustomization named `prod-sync` in `flux-system`. Check their conditions to see the fetched revision and any apply errors.

If a manifest needs a CRD that is missing, the application can fail. Flux retries at the configured interval while Chomage continues reconciling other resources. Ensure the missing CRD can be installed independently. Flux does not wait for workload health or force replacements.

## Removing resources

Flux prunes resources in its inventory when they disappear from the manifests it applies. For example, moving a Certificate to another namespace creates a new Certificate and removes the old one. Removing a Package uninstalls its release, including the operator if you remove its Package.

Deleting GitSync removes its Flux Kustomization. The Kustomization uses `deletionPolicy: Orphan` so stopping synchronization leaves the remaining resources in place. A commit that removes other manifests alongside GitSync can still prune those resources.

When upgrading from a version with pruning disabled, check for resources already missing from the Flux inventory. Enabling pruning alone cannot clean up those older resources.

[API definition](../../../packages/git-sync/crds/gitsyncs.yaml)
