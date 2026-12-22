# Chomage editor

The editor reads the instance's `main` branch and publishes reviewed transactions. It is the only platform workload with the cluster Git writer. The CLI works independently using its own checkout and bootstrap identity. Both use [resource transactions](../../configuration/transactions/) and [Git publication](../../integrations/gitaccess/).

## Access

Bootstrap isolates the runtime and installer in `chomage-editor`. Bootstrap grants the [updater](../../docs/resources/updater/update-policy.md) Application patch access. Ordinary Applications have no default editor access. Declare a [Permission](../../docs/resources/editor/permission.md) for a trusted Application and run bootstrap. The ingress policy allows HTTPS from `chomage-updater` and application namespaces with the `chomage.dev/application` label. Access to declarations requires an explicit grant.

Use `https://chomage-editor.chomage-editor.svc` with `ca.crt` from ConfigMap `chomage-editor-tls` in `chomage-editor`. Fetch this public certificate through the Kubernetes API with a projected API token and the cluster CA. Project a separate ServiceAccount token with audience `chomage-editor`. Reload credentials and refresh the certificate on rotation. Send the editor token as a Bearer credential only to the verified service. Never forward a ServiceAccount token to a browser.

[TokenReview](https://kubernetes.io/docs/concepts/security/service-accounts/) verifies the caller. For each permission the editor sends a [SubjectAccessReview](https://kubernetes.io/docs/reference/kubernetes-api/definitions/subject-access-review-v1-authorization/) with the authenticated identity, groups and extra attributes. Checks target the `git.chomage.dev` group, version `v1`, in the instance sync namespace. The editor qualifies each [resource's plural name](../../docs/resources/README.md) with its API group, for example `networkmembers.networking.chomage.dev` or `keys.chomage.dev/ciphertext`. These grants apply only to Git.

For [resources supplied by an Application](../../docs/resources/core/application.md#resources-supplied-by-an-application), bootstrap includes `catalog` in the same rule as the qualified resource. The editor checks this grant before resolving the requested kind from the installed definitions. It then checks the exact resource and operation before returning data or accepting an edit.

### Permissions

Bootstrap creates a Role and RoleBinding per Permission in the sync namespace. Each binding selects the UID-specific runtime ServiceAccount of an isolated Application. The `permissions` resource follows the same checks as any other declaration. Only a bootstrap run changes editor grants.

| Request | Required access |
| --- | --- |
| List all | One `list` check per kind. Only permitted kinds appear. |
| List a kind or read a named declaration | `list` on the kind or `get` on the name, respectively. |
| Create | `create` on the requested resource. |
| Patch or delete | `get` and the corresponding `patch` or `delete` on the name. |
| Edit a named-group Application | Also require the same write verb on `applications/namespace` for the logical group. The updater can patch just the version and digest with `applications/pin`. |
| Edit an isolated Application | Use trusted Git directly. The editor rejects changes. |
| Edit an Automatic UpdatePolicy | Also require Application patch authority for the old and new automatic targets, including their namespace or platform checks. Only the workstation can grant or revoke `allowPlatformUpdate`, including by creating or deleting the policy. |
| Edit `Application/chomage` or a selected platform Registry | Also require the same verb on `applications/platform` or `registries/platform`. |
| Edit a Registry with a credential before or after the change | Also require the same verb on `registries/credential`. |
| Retrieve encrypted Key material | Named `get` on both `keys` and `keys/ciphertext`. Lists and ordinary reads expose only the Key type. Previews show the type and SHA-256 of the encoded ciphertext. |

Even a broad grant cannot replace machine identity pins, change Cluster trust, repository or operator delegation, or alter foundational Keys. Only non-recovery WireGuard and registry Keys may be edited with explicit Key write permissions. Supply already encrypted material. Collection validation checks format and references. Only the workstation can run the full recovery check.

## One edit

1. Read `GET /v1/resources/chomage.dev/Application/welcome`. The response contains a Git `revision` and a `resources` array of authored declarations. Omit the name to list Applications, or use `GET /v1/resources` to list all visible resources.
2. Submit the following JSON to `POST /v1/transactions/preview`, replacing the revision with the returned commit ID.

```json
{
  "baseRevision": "<revision>",
  "operations": [
    {
      "op": "patch",
      "group": "chomage.dev",
      "kind": "Application",
      "name": "welcome",
      "patch": {"values": {"message": "Hello from the editor"}}
    }
  ]
}
```

3. Review the returned `changes` containing before and after specs. Submit the same body with the returned `approval` added at the top level to `POST /v1/transactions`. The approval binds the ServiceAccount name and UID, base revision, entire Git diff and live binding. The editor repeats authentication and authorization before publication. The API omits neighboring YAML and comments from previews to protect unrelated declarations. A caller that can preview can also submit a change.
4. The response contains the verified `revision` and `changed` flag. Flux handles ordinary delivery independently. The access controller reconciles workload namespaces. Bootstrap reconciles editor grants against the current Application UID.

Use one operation per group, kind and name. A `patch` is a merge patch on the spec, with null removing a field and arrays replaced as a whole. A `create` takes a complete `spec`. A `delete` takes only the operation and identity. The editor picks the file, preserves untouched documents and may normalize formatting in edited documents. All operations must leave a valid collection. An unchanged proposal creates no commit.

The editor checks the instance binding and complete collection, including declarations it does not expose. Each changed identity needs its own authorized operation. A denial rejects the entire request with HTTP 403. An unavailable or inconclusive review stops the request with HTTP 503. Register the `git-writer` deploy key at the Git host to permit publication.

A stale revision or invalidated approval returns HTTP 409. Refresh and review the current state. HTTP 502 means publication could not be confirmed. Inspect remote history before deciding whether a new edit is needed. The service uses a temporary bare Git repository, one request at a time. HTTP 503 can indicate a busy editor, an unavailable Git remote or an unverifiable binding.

## Packaging

Run `make editor` to compile the server. Build the [image](Dockerfile) from the product root. It runs Git and OpenSSH with the pinned host key and separate reader and writer profiles. The [chart](chart/) uses a single replica with a read-only root filesystem and temporary scratch storage. The [HelmRelease](releases/editor.yaml) supplies the binding, registry and image digest.
