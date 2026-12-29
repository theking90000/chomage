# Git

`git-publish` and `chomage-k8s` read committed YAML from a local repository (`-dir`, default `.`).
`-commit` pins a hash or follows a reference (default `HEAD`) on each pass.

Git gives the [publisher](../packages/publish) the complete list of declarations.
The publisher synchronizes all inventory-wide custom resources in the dedicated Resources API supplied by the environment.
It creates missing declarations, updates differences and deletes omissions, including the last declaration.
A failed read leaves the inventory intact. Each subsystem maintains its own resource definitions.

## Git Editor

The [editor library](../packages/git/editor) reads a pinned commit and produces
a patch in memory. The [CLI](../cmd/chomage/main.go) already uses it for local
setup. Keep local commits and optional pushes available without a cluster.

### Agreed deployment direction

Keep `packages/` for reusable code. Put independently deployable applications
under `applications/`, starting with `applications/git-editor/`. A Package
selects a Helm chart and its OCI manifest digest. Git Editor has its own image,
chart and upgrade schedule. It can change independently of the operator.
See [CI and publishing](ci/README.md).

The chart uses two settings in `Package.spec.values`.

```yaml
gitSync: production
credential: production-write
```

- Git Editor reads `spec.url` and `spec.branch` from the named cluster-scoped
  [GitSync](../packages/git-sync/crds/gitsyncs.yaml). Grant only `get` on
  that name. Missing GitSync blocks the request. Keep GitSync's own credential
  read-only. Only the editor gets a separate repository-scoped writer.
- The chart requests the writer through the existing
  [Secret annotations](../packages/secrets/secrets.go). For example,
  `credentials.chomage.dev/ssh: production-write` on a chart-managed Secret
  requests the entire decrypted Credential in the `ssh` key. Leave that key out
  of chart data. Mount the directory read-only and reopen the file per operation
  so projected updates are visible. Reuse the SSH payload with `identity`,
  `known_hosts` and optional `password`. The app needs neither Secret API access
  nor an age identity. Revocation at the Git provider is separate work.

### In-cluster access

The [Git Editor application](../docs/applications/git-editor.md) serves HTTP through
an internal Service. Kubernetes assigns the address and clients use Service DNS.
The ServiceAccount grants access to the named GitSync. HTTP callers are
unauthenticated in this release. Treat every client with network access as a
repository writer.

Preview and publish are stateless. The library checks the repository, branch,
base commit and diff and requires the same tip at push time. A successful push
establishes publication alone. Verify deployment separately through Flux.
