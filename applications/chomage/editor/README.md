# Chomage editor

The editor reads the instance's `main` branch and publishes reviewed transactions. It is the only platform workload with the cluster Git writer. The CLI works independently using its own checkout and bootstrap identity. Both use [resource transactions](../../../configuration/editor/) and [Git publication](../../../integrations/gitaccess/).

## Access

Bootstrap reserves the `chomage-editor` namespace, provisions the runtime and installer accounts, and creates a separate `chomage-editor-client` ServiceAccount there. No consumer runs as that identity by default. It can select, change and delete ordinary applications, which includes authority to select executable code in the workload namespace. Never assign this identity to an untrusted chart. Ordinary workloads cannot grant themselves access by naming a ServiceAccount in their own namespace.

Connect from an authorized Pod in the editor namespace to `https://chomage-editor.chomage-editor.svc`. Mount the public `ca.crt` from ConfigMap `chomage-editor-tls` and a projected ServiceAccount token with audience `chomage-editor`. Use the CA for server verification and send the token as a Bearer credential. Reload projected files on rotation. The server publishes a fresh CA at startup and checks caller identity and audience through TokenReview. Never forward a ServiceAccount token to a browser.

## One edit

1. Read `GET /v1/resources/Application/welcome`. The response contains a Git `revision` and a `resources` array of authored declarations. Omit the name or both path components to list visible resources.
2. Submit the following JSON to `POST /v1/transactions/preview`, replacing the revision with the returned commit ID.

```json
{
  "baseRevision": "<revision>",
  "operations": [
    {
      "op": "patch",
      "kind": "Application",
      "name": "welcome",
      "patch": {"version": "1.0.1"}
    }
  ]
}
```

3. Review the returned `changes` containing before and after specs. Submit the same body with the returned `approval` added at the top level to `POST /v1/transactions`. The approval binds the base revision, entire Git diff and live access grant. The API omits neighboring YAML and comments from previews to protect unrelated declarations. A caller that can preview can also submit a change.
4. The response contains the verified `revision` and `changed` flag. Flux handles delivery independently.

Use one operation per kind and name. A `patch` is a merge patch on the spec, with null removing a field and arrays replaced as a whole. A `create` takes a complete `spec`. A `delete` takes only the operation and identity. The editor picks the file, preserves untouched documents and may normalize formatting in edited documents. All operations must leave a valid collection. An unchanged proposal creates no commit.

The API currently permits ordinary Applications only. Use the CLI or manual Git review for platform pins, credentials, registries and infrastructure. The editor checks the instance binding and the complete collection, including declarations it does not expose. It never decrypts Keys. Register the `git-writer` deploy key at the Git host to permit publication.

A stale revision or invalidated approval returns HTTP 409. Refresh and review the current state. HTTP 502 means publication could not be confirmed. Inspect remote history before deciding whether a new edit is needed. The service uses a temporary bare Git repository, one request at a time. HTTP 503 can indicate a busy editor, an unavailable Git remote or an unverifiable binding.

## Packaging

Run `make editor` to compile the server. Build the [image](Dockerfile) from the product root. It runs Git and OpenSSH with the pinned host key and separate reader and writer profiles. The [chart](chart/) uses a single replica with a read-only root filesystem and temporary scratch storage. The [platform release](../../../docs/gitops.md#publishing) supplies the binding, registry and image digest.
