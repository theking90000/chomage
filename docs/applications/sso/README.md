# Single sign-on with Pocket ID

Use SSO to let people sign in to several OpenID Connect (OIDC) applications
with a passkey. You can manage group permissions in Git while an administrator
adds members in Pocket ID. Each application must enforce the permissions it
receives. An application without a grant denies new sign-ins through Pocket ID.

## Prepare a private first sign-in

**The first person to complete setup on an empty database becomes administrator.**

Restrict the hostname to the intended administrator before publishing the Package.
Use a private [Edge](../edge/README.md) or restrict traffic at the firewall.
The CLI suggests `internet`. Stop if you cannot restrict access.

Choose a stable, dedicated hostname for the passkeys. The default route uses
[Ingress](../ingress/README.md), [DNS](../dns/README.md) and
[Certs](../certs/README.md) for HTTPS. If you provide your own route, set
`ingress.enabled: false` and serve the same hostname over HTTPS.

Install one SSO instance per cluster. You need a filesystem
[StorageClass](../storage/README.md) that supports ReadWriteOnce.
Use a trusted cluster. The bundled Pocket ID Operator can manage Secrets and
workloads across namespaces. Limit who can edit Pocket ID resources, register
application callbacks and grant access.

## Install SSO

Run this once in your cluster repository.

```sh
chomage add sso
```

Choose the chart repository and tag, Edge, hostname, storage class,
optional claim name and encryption [Credential](../../credentials.md).
If the Credential is missing, the CLI offers to generate a random key and
encrypt it for your personal identity and the cluster operator. When restoring
a database, stop if the original key is missing.

For YAML, use the [shared Repository and digest instructions](../README.md#declare-a-package-in-yaml).
Replace the digest, storage class, Credential name, Edge and domain with your
own. The referenced Credential must already be readable by the operator.

```yaml package
apiVersion: packages.chomage.dev/v1
kind: Package
metadata: {name: sso}
spec:
  repositoryRef: {name: official}
  chart: sso
  digest: "sha256:<64 hexadecimal characters>"
  values:
    storageClassName: local-ssd
    credentialsRef: {name: pocket-id-encryption}
    ingress:
      edge: private
      domain: sso.example.com
```

### Package settings

All paths are relative to `spec.values`.

| Field | Type | Effect |
| --- | --- | --- |
| `storageClassName` | string | Required even with a custom claim name. Selects the SQLite storage class. |
| `pvcName` | string | Defaults to `pocket-id-data`. Names the claim the Package creates in `chomage-system`. Changing it can start an empty database and reopen setup. |
| `storageSize` | quantity | Defaults to `1Gi`. Expansion depends on the storage class. |
| `credentialsRef.name` | string | Required. Names a dedicated Credential for the persistent encryption key. Keep plaintext out of Git. |
| `ingress.domain` | string | Required even with external routing. Use the hostname without scheme or path. The issuer is `https://` followed by this name. |
| `ingress.edge` | string | Defaults to `internet`. Selects the Edge for the root HTTPRoute. |
| `ingress.enabled` | boolean | Defaults to `true`. With `false`, route to Service `pocket-id` on port 1411 yourself. |
| `sessionDuration` | integer | Pocket ID browser session in minutes, default 43200 (30 days). Application sessions and tokens expire separately. |
| `image` | string | The published chart supplies the Chomage SSO image. Override only with a compatible build. |

## Enroll the administrator

1. Review the local commit and [publish it to the tracked branch](../../init-example.md#sync-from-git).
   Wait for Package `sso` to report `status.ready: true` for its current generation.
   Verify the certificate from the administrator’s network. From a network
   outside the allowed range, confirm the setup page is unreachable.
2. Open `https://sso.example.com/signup/setup` on your domain. Create the
   administrator **before declaring any [SSOUser](sso-user.md)**. An existing
   user closes first-time setup. If setup is unavailable unexpectedly, keep
   access restricted and check which database and accounts you are using.
3. Enroll a backup passkey and verify administrator sign-in in a fresh browser
   session. Keep this account outside Git management. You can now extend
   network access to the intended users.

## Give a group access to one application

Suppose Reports runs in the existing `apps` namespace and supports OIDC.
Replace its callback with the exact HTTPS URL from your application.
Publish these resources through branch synchronization.

```yaml
apiVersion: sso.chomage.dev/v1
kind: OIDCClient
metadata: {name: reports, namespace: apps}
spec:
  displayName: Reports
  redirectUris: ["https://reports.example.com/callback"]
  permissions: [{name: read}, {name: write}]
  secretName: reports-oidc
---
apiVersion: sso.chomage.dev/v1
kind: SSOGroup
metadata: {name: editors, namespace: chomage-system}
spec:
  displayName: Editors
  grants:
    - clientRef: {namespace: apps, name: reports}
      permissions: [read, write]
```

The [OIDCClient](oidc-client.md) registers Reports and requests a Secret.
The [SSOGroup](sso-group.md) grants both permissions to Editors.
Omitting `members` keeps membership editable in Pocket ID.

1. Check that both resources report `Ready` for their current generations.
   Configure Reports to read `issuer_url`, `client_id` and `client_secret`
   from Secret `apps/reports-oidc`. Request the `openid` scope and map
   the `permissions` array from the ID token or UserInfo to read and write
   privileges.
2. Create an ordinary account in Pocket ID. With no other grants, verify
   that a fresh sign-in to Reports fails before assigning the account.
3. Add the account to Editors in Pocket ID. Start a new sign-in and verify
   that the account can both read and edit reports. A successful login
   alone does not verify the application's permission mapping.
4. Create a second group named `viewers` with display name `Viewers` and
   `permissions: [read]` for the same client. Verify that a member of only
   this group can view a report and cannot edit it.

If the application must install before SSO, use the
[optional ConfigMap](oidc-client.md#register-before-installing-sso).
During a provider outage, new sign-ins and token refreshes can fail.
Existing sessions may continue until they expire.

## Recover or remove SSO

Keep a consistent SQLite backup and the original encrypted Credential with
independent recovery access. Before restoring, restrict the Edge and stop
all writers. Keep the Package out of a replacement cluster until the
storage provider has restored the volume and the original Credential is
available. Plan how the chart-managed claim will bind to the recovered
storage. Setting `pvcName` alone does not import an existing claim. Verify
existing accounts and passkeys before reopening the route. Reverting a Git
commit cannot restore data or re-encrypt it with a different key.

Before [removing the Package](../README.md#remove-an-application), arrange
another way into dependent applications. Remove grants, clients and groups
while SSO still runs. For discovered clients, remove the source ConfigMap.
Wait for the generated client Secrets to disappear and confirm removal
in Pocket ID before uninstalling. Removing a managed
group deletes it. Removing an SSOUser leaves the account in Pocket ID.
The data claim and API definitions survive uninstall. Retained definitions
alone cannot process declarations or serve logins.

## Read resource status

For OIDCClient, SSOGroup and SSOUser, check the `Ready` condition.
The installation Package uses the separate boolean `status.ready`.
Compare `status.observedGeneration` (integer) with `metadata.generation`.
A mismatch means the status describes an older declaration. The string
`status.reason` also appears in the Ready entry of `status.conditions[]`.
Its `type`, `status` and `reason` are strings. Only `Ready` sets
`status` to `"True"`. The other reasons set it to `"False"`.

| Reason | What to check |
| --- | --- |
| `Ready` | Pocket ID resources report readiness for the observed configuration. Verify a fresh application sign-in separately. |
| `Provisioning` or `Deleting` | Wait for creation, update or cleanup. If it persists, check the corresponding Pocket ID resource. |
| `OwnershipConflict` | Another owner controls the same resource name. Choose a distinct name before retrying. |
| `ReadFailed` or `UpstreamNotReady` | Check API access and the upstream Ready condition. A failed read or write can also leave the previous status in place. |
| `InvalidClient` | Check callback URLs, permission names and the Secret name on the client. |
| `UnresolvedGrant` | Check the group’s client namespace, name and permission list. Valid grants can still work. |
