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

The first deployment would use two settings in `Package.spec.values`.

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

### Next implementation steps

1. **Publish a reviewed edit.** Start with a library test against a local bare
   remote. Use the existing session and diff. Bind review to repository, branch,
   full base commit and exact changes. Recheck the target before publishing.
   Create one child of the reviewed base in isolation and require the remote
   tip to equal that base at push time. An ordinary push can recreate a deleted
   branch or undo a rewind. A shared index can include unrelated staged edits.
   Test those cases and verify the source checkout is untouched.
2. **Serve requests.** Keep the proposed preview and publish operations
   stateless. Fail on stale review, invalid input or rejected push. Report an
   uncertain result if the response is lost. Leave retries, merging and renewed
   approval to the caller. Keep credentials and diff contents out of logs.
   Decide how callers authenticate and who may read or publish before exposing
   an endpoint. The Go signature, HTTP routes and review representation remain
   proposals.
3. **Package and verify.** Publish a separate image and chart. Exercise a
   reviewed Package digest change through GitSync and Flux, check the deployed
   revision and verify that changing GitSync after preview invalidates review.
   A successful push establishes publication alone.

Later work includes provider-side credential rotation and revocation, then
automatic chart digest updates in Git. Keep the [roadmap](../docs/roadmap.md)
as the milestone list. No directory migration is planned.
