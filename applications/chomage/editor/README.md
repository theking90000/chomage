# Chomage editor

The editor reads the instance's `main` branch and publishes reviewed transactions. It is the only platform workload with the cluster Git writer. The CLI works independently using its own checkout and bootstrap identity. Both use [resource transactions](../../../configuration/editor/) and [Git publication](../../../integrations/gitaccess/).

## Access

Bootstrap isolates the runtime, installer and client ServiceAccounts in `chomage-editor`. No client workload runs by default. The chart accepts HTTPS connections from that namespace only. Only trusted platform installers should be able to create workloads there.

Use `https://chomage-editor.chomage-editor.svc` with `ca.crt` from ConfigMap `chomage-editor-tls` and a projected ServiceAccount token with audience `chomage-editor`. Reload both files on rotation. Send the token as a Bearer credential only to the verified service. Never forward a ServiceAccount token to a browser.

[TokenReview](https://kubernetes.io/docs/concepts/security/service-accounts/) verifies the caller. For each permission the editor sends a [SubjectAccessReview](https://kubernetes.io/docs/reference/kubernetes-api/definitions/subject-access-review-v1-authorization/) with the authenticated identity, groups and extra attributes. Checks target the `editor.chomage.dev` group, version `v1`, namespace `chomage-editor` and the [resource's plural name](../../../docs/resources/README.md). This group exists solely for authorization. It grants no direct writes to the live `chomage.dev` objects.

### Permissions

The [bootstrap roles](../../../integrations/flux/resources/editor.go) give `chomage-editor-client` read access to every kind and write access to Applications, Machines, Networks, NetworkMembers, ClusterMembers, ClusterAccesses and Registries, subject to the restrictions below. This includes selecting workload code and requesting infrastructure changes. It grants no access to the Git credentials. Bootstrap verifies the dedicated namespace's Role and RoleBinding inventory. Add trusted identities and their grants there with the platform, rather than installing ad hoc bindings.

| Request | Required access |
| --- | --- |
| List all | One `list` check per kind. Only permitted kinds appear. |
| List a kind or read a named declaration | `list` on the kind or `get` on the name, respectively. |
| Create | `create` on the requested resource. |
| Patch or delete | `get` and the corresponding `patch` or `delete` on the name. |
| Edit `Application/chomage` or a selected platform Registry | Also require the same verb on `applications/platform` or `registries/platform`. |
| Edit a Registry with a credential before or after the change | Also require the same verb on `registries/credential`. |
| Retrieve encrypted Key material | Named `get` on both `keys` and `keys/ciphertext`. Lists and ordinary reads expose only the Key type. Previews show the type and SHA-256 of the encoded ciphertext. |

For example, the following [Role rule](https://kubernetes.io/docs/reference/access-authn-authz/rbac/) permits reading and patching a single network peer. The caller must know its name because the rule does not grant list access.

```yaml
rules:
  - apiGroups: ["editor.chomage.dev"]
    resources: ["networkmembers"]
    resourceNames: ["laptop"]
    verbs: ["get", "patch"]
```

Even a broad grant cannot replace machine identity pins, change Cluster trust, repository, namespaces, registry selection or operator delegation, or alter foundational Keys. Only non-recovery WireGuard and registry Keys may be edited with explicit Key write permissions. Supply already encrypted material. Collection validation checks format and references. Only the workstation can run the full recovery check.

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

3. Review the returned `changes` containing before and after specs. Submit the same body with the returned `approval` added at the top level to `POST /v1/transactions`. The approval binds the ServiceAccount name and UID, base revision, entire Git diff and live binding. The editor repeats authentication and authorization before publication. The API omits neighboring YAML and comments from previews to protect unrelated declarations. A caller that can preview can also submit a change.
4. The response contains the verified `revision` and `changed` flag. Flux handles delivery independently.

Use one operation per kind and name. A `patch` is a merge patch on the spec, with null removing a field and arrays replaced as a whole. A `create` takes a complete `spec`. A `delete` takes only the operation and identity. The editor picks the file, preserves untouched documents and may normalize formatting in edited documents. All operations must leave a valid collection. An unchanged proposal creates no commit.

The editor checks the instance binding and complete collection, including declarations it does not expose. Each changed identity needs its own authorized operation. A denial rejects the entire request with HTTP 403. An unavailable or inconclusive review stops the request with HTTP 503. Register the `git-writer` deploy key at the Git host to permit publication.

A stale revision or invalidated approval returns HTTP 409. Refresh and review the current state. HTTP 502 means publication could not be confirmed. Inspect remote history before deciding whether a new edit is needed. The service uses a temporary bare Git repository, one request at a time. HTTP 503 can indicate a busy editor, an unavailable Git remote or an unverifiable binding.

## Packaging

Run `make editor` to compile the server. Build the [image](Dockerfile) from the product root. It runs Git and OpenSSH with the pinned host key and separate reader and writer profiles. The [chart](chart/) uses a single replica with a read-only root filesystem and temporary scratch storage. The [platform release](../../../docs/gitops.md#publishing) supplies the binding, registry and image digest.
