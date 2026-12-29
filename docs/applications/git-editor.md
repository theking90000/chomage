# Git Editor

Git Editor gives cluster components an HTTP API to read YAML declarations,
review a diff and commit changes to the branch selected by a
[GitSync](../resources/git.chomage.dev/git-sync.md). The editor works in
memory and stores no drafts. After a push, Flux picks up the new commit on
its next sync.

## Access and prerequisites

**Every client that can reach the HTTP API can read the repository's
declarations and publish changes.** This release has no caller authentication.
Keep the Service internal and restrict network access to trusted workloads.
The editor's ServiceAccount lets it read the selected GitSync. It does not
control which clients can call the editor.

- Select an existing GitSync, such as `prod-sync`. The editor reads its
  `spec.url` and `spec.branch`. Keep the GitSync deploy key read-only.
- Give Git Editor a separate repository-scoped SSH key with permission to
  read and push to that branch. Encrypt the [SSH mapping](../resources/git.chomage.dev/git-sync.md#ssh-access)
  as a [Credential](../resources/credentials.chomage.dev/credential.md)
  named `prod-write`. Include `identity`, `known_hosts` and, for an encrypted
  key, `password`. Use verified plain hostnames or `[host]:port` entries.
  Hashed names, patterns and markers are unsupported.
- Make the encrypted Credential available in the cluster and ensure the
  operator can decrypt it. The chart requests it through the
  [Secret annotation](../resources/packages.chomage.dev/package.md#annotated-secrets)
  `credentials.chomage.dev/ssh`. The editor rereads the mounted file on each
  request. Revoke retired keys at the Git provider.

## Install

Use the [official Repository](../resources/packages.chomage.dev/package.md).
Resolve the chart tag and substitute the returned digest in the Package.

```sh
oras resolve ghcr.io/theking90000/chomage/chomage-git-editor:main
```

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
    gitSync: prod-sync
    credential: prod-write
```

Commit the Package alongside the other declarations. Check the
[installation status](README.md#install-an-application) and wait for the
Deployment to become ready.

```sh
kubectl -n chomage-system rollout status deployment/git-editor
kubectl -n chomage-system get service git-editor
```

## Connect from a Pod

The chart creates a ClusterIP Service on port 80. Kubernetes allocates the
address and keeps DNS up to date. For the example above, a Pod in
`chomage-system` can use `http://git-editor`. From another namespace use
`http://git-editor.chomage-system.svc`. The Service forwards traffic to
port 8080 on the editor Pod. No Ingress is installed.

For an optional workstation session, run
`kubectl -n chomage-system port-forward service/git-editor 8080:80` and use
`http://127.0.0.1:8080` as the API address.

## HTTP API

| Method and path | Result |
| --- | --- |
| `GET /resources` | Full commit hash in `base` and an array of `resources` |
| `GET /resources/{apiVersion}/{kind}/{name}` | The current `base` and one `resource`. Encode the slash in the API version as `%2F`. |
| `POST /preview` | Repository `url`, `branch`, `base` and a unified `diff`. No write occurs. |
| `POST /publish` | The new `commit` hash on success |

Send JSON with `Content-Type: application/json`. Both POST requests take
`base` and an ordered array of `changes`. Each change identifies a declaration
by `apiVersion`, `kind` and `name`. Set `operation` to `create` with a complete
`spec`, `patch` with a JSON merge patch for the spec, or `delete` without a
spec. For a patch, `null` removes a field and an array replaces the whole list.

## Review and publish an edit

This example uses Bash, curl and jq inside the cluster. Choose an existing
Package whose chart accepts a `replicas` value. Keep responses private because
a diff may include values from adjacent declarations.

```bash
api=http://git-editor.chomage-system.svc
curl -fsS "$api/resources" | jq '.resources[].metadata.name'
item=$(curl -fsS "$api/resources/packages.chomage.dev%2Fv1/Package/example")
edit=$(jq -c '{base, changes: [{
  operation: "patch", apiVersion: .resource.apiVersion, kind: .resource.kind,
  name: .resource.metadata.name, spec: {values: {replicas: 2}}
}]}' <<< "$item")
review=$(curl -fsS --json @- "$api/preview" <<< "$edit")
jq -r '.url, .branch, .base, .diff' <<< "$review"
```

Check the destination and every change. To approve the edit, submit the
original changes, the complete preview and a commit message together.

```bash
printf '%s\n' "$edit" "$review" |
  jq -s '.[0] + .[1] + {message: "Scale example to two replicas"}' |
  curl --fail-with-body --json @- "$api/publish"
```

The editor reconstructs the edit and checks the destination, base commit and
diff before pushing. It makes one push attempt. Check [Flux progress](../resources/git.chomage.dev/git-sync.md#progress-and-retries)
separately to verify deployment.

## If publication fails

- **400 or 404** — Check the change format and resource identity. An empty
  diff cannot be published.
- **409** — Reload the branch, preview the changes again and review the new
  result. Git Editor never merges a stale edit.
- **502 or a lost response** — Check Git access and inspect the remote branch
  before retrying. When the response includes `candidate`, look for that
  commit in the branch history. The push may already have succeeded.
- **503** — Check that the selected GitSync exists, has an SSH URL and is
  readable by the editor's ServiceAccount.
