# Git Editor

Use a Kubernetes port-forward to review and publish YAML edits to one GitSync
branch. Each request opens the branch in memory. The editor keeps no drafts.

## Install

Publish the chart with the application image pinned in `image`. For a local
build, use `docker build -f applications/git-editor/Dockerfile .` at the
repository root. Substitute the published **chart manifest digest** below.

```yaml
apiVersion: packages.chomage.dev/v1
kind: Package
metadata:
  name: git-editor
spec:
  repositoryRef:
    name: official
  chart: chomage-git-editor
  digest: sha256:<chart-manifest-digest>
  values:
    gitSync: production
    credential: production-write
```

The service account can get the named GitSync. Its URL and branch determine
the destination. Keep the GitSync deploy key read-only. Give the editor a
separate repository-scoped writer with read and push access.

The chart requests the writer through `credentials.chomage.dev/ssh`. The
operator must be able to decrypt the named Credential. Its plaintext is the
[SSH mapping](../../docs/resources/git.chomage.dev/git-sync.md#ssh-access)
with `identity`, `known_hosts` and optional `password`. Use verified, explicit
hostnames in known_hosts, or `[host]:port` for a nonstandard port. Hashed
names, patterns and markers are unsupported. The editor rereads the mounted
file per request. Revoke old keys at the provider.

## Access

The server binds to Pod loopback. The chart creates no Service or Ingress.
Only allow trusted repository writers to port-forward to this Pod. Anyone
with access to the listener can read declarations and publish changes.
Use a trusted workstation and keep the tunnel on localhost.

```sh
kubectl -n chomage-system port-forward deployment/git-editor 8080:8080
```

## Review and publish

Use another terminal. Keep responses private because declarations and
neighboring lines in a diff may contain sensitive data.

```sh
api=http://127.0.0.1:8080
curl -fsS "$api/resources" | jq '.resources[].metadata.name'
item=$(curl -fsS "$api/resources/packages.chomage.dev%2Fv1/Package/example")
edit=$(jq -c '{base, changes: [{
  operation: "patch", apiVersion: .resource.apiVersion, kind: .resource.kind,
  name: .resource.metadata.name, spec: {values: {replicas: 2}}
}]}' <<< "$item")
review=$(curl -fsS --json @- "$api/preview" <<< "$edit")
jq -r '.url, .branch, .base, .diff' <<< "$review"
```

After reviewing the destination and diff, submit the same changes with the
full preview and a commit message.

```sh
printf '%s\n' "$edit" "$review" |
  jq -s '.[0] + .[1] + {message: "Scale example to two replicas"}' |
  curl --fail-with-body --json @- "$api/publish"
```

Changes run in order. Use `create` with a complete spec, `patch` with a JSON
merge patch for the spec, or `delete` without a spec. Encode the slash in an
API version as `%2F`. The editor checks declaration structure. Application
schemas and deployment readiness remain separate concerns.

A successful publish returns `commit`. On HTTP 409, reload and review again.
If a push is unconfirmed, check the remote branch for the returned
`candidate` commit before retrying. The editor never merges or retries.
