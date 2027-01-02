# Single sign-on with Pocket ID

Use SSO to let people sign in to several OpenID Connect (OIDC) applications
with a passkey. You can manage group permissions in Git while an administrator
adds members in Pocket ID. Each application must enforce the permissions it
receives. An application without a grant denies new sign-ins through Pocket ID.

## Choose the administrator and hostname

The SSO Package provisions an administrator before publishing its HTTPS
route. You enroll a passkey with a one-time link from a Kubernetes Secret.
Prepare [administrative access](../../access.md) so you can retrieve it.

**Verify the username and email before publishing.** Pocket ID can adopt
a matching account by username or email and grant it administrator rights.
Use a dedicated account. The profile remains managed by the Package.
Keep its username and email out of ordinary SSOUser declarations.

Choose a stable, dedicated hostname for the passkeys. The default route uses
[Ingress](../ingress/README.md), [DNS](../dns/README.md) and
[Certs](../certs/README.md) for HTTPS. If you provide your own route, set
`ingress.enabled: false` and wait for the administrator checks below before
exposing the Service yourself. The built-in check cannot block a separate
route or direct access to the cluster network.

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

Choose the chart repository and tag, [Edge](../edge/README.md), hostname,
administrator username and email, storage class,
optional claim name and encryption [Credential](../../credentials.md).
If the Credential is missing, the CLI offers to generate a random key and
encrypt it for your personal identity and the cluster operator. When restoring
a database, stop if the original key is missing.

For YAML, use the [shared Repository and digest instructions](../README.md#declare-a-package-in-yaml).
Replace the digest, administrator details, storage class, Credential name,
Edge and domain with your own. The referenced Credential must already be readable by the operator.

```yaml package
apiVersion: packages.chomage.dev/v1
kind: Package
metadata: {name: sso}
spec:
  repositoryRef: {name: official}
  chart: sso
  digest: "sha256:<64 hexadecimal characters>"
  values:
    admin:
      username: operator
      email: ops@example.com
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
| `admin.username` | string | Required. Use 1–50 ASCII letters, digits or `_.@-`, starting and ending with a letter or digit. |
| `admin.email` | string | Required email address controlled by the administrator. The login link is delivered through Kubernetes. |
| `storageClassName` | string | Required even with a custom claim name. Selects the SQLite storage class. |
| `pvcName` | string | Defaults to `pocket-id-data`. Names the claim the Package creates in `chomage-system`. Choose it at installation. [Upgrades cannot change the claim](#recover-or-remove-sso). |
| `storageSize` | quantity | Defaults to `1Gi`. Expansion depends on the storage class. |
| `credentialsRef.name` | string | Required. Names a dedicated Credential for the persistent encryption key. Keep plaintext out of Git. |
| `ingress.domain` | string | Required even with external routing. Use the hostname without scheme or path. The issuer is `https://` followed by this name. |
| `ingress.edge` | string | Defaults to `internet`. Selects the Edge for the root HTTPRoute. |
| `ingress.enabled` | boolean | Defaults to `true`. With `false`, route to Service `pocket-id` on port 1411 yourself. |
| `sessionDuration` | integer | Pocket ID browser session in minutes, default 43200 (30 days). Application sessions and tokens expire separately. |
| `image` | string | The published chart supplies the Chomage SSO image. Override only with a compatible build. |

## Enroll the administrator

Review the local commit and [publish it to the tracked branch](../../init-example.md#sync-from-git).
Wait for Package `sso` to report `status.ready: true` for its current generation.
The Package creates PocketIDUser `bootstrap-admin` in `chomage-system`.
Check your cluster context and the account before reading any Secret.

```sh
kubectl config current-context
kubectl -n chomage-system get pocketiduser.pocketid.internal bootstrap-admin \
  -o custom-columns='USER:.spec.username.value,EMAIL:.spec.email.value,ADMIN:.status.isAdmin,ID:.status.userID,GEN:.metadata.generation,OBSERVED:.status.conditions[?(@.type=="Ready")].observedGeneration,READY:.status.conditions[?(@.type=="Ready")].status,EXPIRES:.status.loginCode.expiresAt'
```

Check the expected identity, a nonempty ID, matching generations,
`ADMIN=true` and `READY=True`. The managed HTTPRoute waits for these
checks and an enabled account. If the account disappears or a successful
read shows it no longer meets the checks, Chomage withdraws its route.
One exception applies to a failed sign-in code renewal. An existing route
stays available while the same administrator is still active and verified.
An initial provisioning failure never opens the route.

A temporary API read error leaves the route unchanged. An existing route
can therefore remain reachable during an outage, while a first installation
waits for confirmation. Expiration of the login link has no effect on routing.

Wait for DNS and a valid TLS certificate on your hostname. If the site
offers to create the first administrator, **stop and restrict access**.
Check the selected volume and account before continuing.

### Retrieve the one-time link

**Anyone who uses the link can sign in as administrator.** Run this only
in a private terminal without output logging. Never paste the result into
Git, a ticket or a shared terminal.

```sh
kubectl -n chomage-system get secret bootstrap-admin-login-code \
  -o go-template='{{.data.url | base64decode}}{{"\n"}}'
```

Verify the hostname, open the link once, and register a passkey and a
backup passkey. Verify a fresh administrator sign-in with a passkey.
The code lasts 60 minutes from issuance. The Secret can remain after
use until expiry. An adopted account receives no automatic link.
If the link has expired or was already used, follow the procedure below.

### Generate a replacement link

Restrict permission to annotate the administrator and to read the Secret.
The following command requests a new link. **It does not invalidate a
previous unused link.** If the old link may have leaked, restrict access
and review active sessions. Keep this one-time request out of Git.

```sh
kubectl -n chomage-system annotate pocketiduser.pocketid.internal bootstrap-admin \
  pocketid.internal/generate-login-code=true --overwrite
kubectl -n chomage-system get pocketiduser.pocketid.internal bootstrap-admin \
  -o go-template='{{if and .metadata.annotations (index .metadata.annotations "pocketid.internal/generate-login-code")}}Pending{{else}}Cleared{{end}}{{"\n"}}'
```

If you see `Pending`, repeat only the last `get` command until it prints
`Cleared`. The operator clears the annotation after writing the Secret. Repeat
the account check and confirm that `EXPIRES` has advanced before
[retrieving the link](#retrieve-the-one-time-link). If the request
stalls, check the PocketIDUser Ready condition and its reason before
retrying. For `LoginCodeError`, check whether another resource owns the
login Secret. For `RateLimited`, let the operator retry the pending request.
Keep the existing passkey available throughout recovery. A new code does not change the encryption Credential.

## Upgrade existing grants

Upgrade the SSO Package and wait for its controller and CRDs before
publishing `identifier` or `grants[].client`, including through an upgraded
Grafana Package. Older SSO controllers reject unknown ConfigMap fields
and can withdraw the registration. Existing `clientRef` grants keep
working. To migrate, first publish the client identifier, check that
only the intended client declares it, then replace `clientRef` with `client`.

## Give a group access to one application

Suppose Reports runs in the existing `apps` namespace and supports OIDC.
Replace its callback with the exact HTTPS URL from your application.
Publish these resources through branch synchronization.

```yaml
apiVersion: sso.chomage.dev/v1
kind: OIDCClient
metadata: {name: reports, namespace: apps}
spec:
  identifier: reports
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
    - client: reports
      permissions: [read, write]
```

The [OIDCClient](oidc-client.md) registers Reports and requests a Secret.
The [SSOGroup](sso-group.md#choose-the-client) grants both permissions
to Editors through the logical identifier `reports`. Editors can exist
before Reports. Use logical identifiers only with trusted publishers.
Omitting `members` keeps membership editable in Pocket ID.

1. Check that both resources report `Ready` and that the group reports
   `GrantsResolved=True` for their current generations.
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

Choose the SQLite claim name before installation. An upgrade checks the
installed instance and its claim before applying changes. It stops if the
name differs or the storage reference cannot be verified. If you accidentally
changed or omitted a custom `pvcName`, restore the original value in Git.
The existing installation continues to use its original claim.

**Never replace a live claim with an empty volume, even under the same name.**
An administrator's readiness on the old database says nothing about accounts
on the new one. For a storage migration, use an offline restore and a fresh
installation. Keep external access closed until you have verified the
administrator against the restored database.

Keep a consistent SQLite backup and the original encrypted Credential with
independent recovery access. Before restoring, restrict the Edge and stop
all writers. Keep the Package out of a replacement cluster until the
storage provider has restored the volume and the original Credential is
available. Plan how the chart-managed claim will bind to the recovered
storage. Setting `pvcName` alone does not import an existing claim. Verify
existing accounts and passkeys before reopening the route. Reverting a Git
commit cannot restore data or re-encrypt it with a different key.

### Uninstall without losing the administrator

1. Arrange another way into dependent applications. Remove grants and
   clients while SSO still runs. For discovered clients, remove the source
   ConfigMap. Wait for the generated Secrets to disappear and confirm
   removal of the clients in Pocket ID.
2. Remove managed groups and SSOUser declarations. Deleting a managed
   group removes its memberships. Removing an SSOUser retains the account.
3. [Remove the Package](../README.md#remove-an-application). Keep the
   operator running until the cleanup Job finishes. It requests removal of
   the fallback policy and the administrator declaration before Helm stops
   the operator. The administrator, enrolled passkeys and SQLite claim
   survive an ordinary uninstall.

If cleanup fails, check whether any client still references
`chomage-sso-deny`, whether Pocket ID is reachable and whether the two
bootstrap resources belong to this release. The Job stops after four
minutes and refuses to delete an administrator marked for removal from
Pocket ID. Resolve the cause and retry the uninstall. **Do not strip
finalizers or bypass the hook.** The retained API definitions alone cannot
process declarations. On reinstall, verify the original account before
[requesting another link](#generate-a-replacement-link).

## Read resource status

For OIDCClient, SSOGroup and SSOUser, check the `Ready` condition.
The installation Package uses the separate boolean `status.ready`.
Compare `status.observedGeneration` (integer) with `metadata.generation`.
A mismatch means the status describes an older declaration. The string
`status.reason` also appears in the Ready entry of `status.conditions[]`.
Its `type`, `status` and `reason` are strings. The Ready condition is true
only for the reason `Ready`. Groups have a separate
[`GrantsResolved` condition](sso-group.md#status-and-revocation) with an
optional string `message` naming unresolved clients and permissions.

| Reason | What to check |
| --- | --- |
| `Ready` | Pocket ID resources report readiness for the observed configuration. Verify a fresh application sign-in separately. |
| `Provisioning` or `Deleting` | Wait for creation, update or cleanup. If it persists, check the corresponding Pocket ID resource. |
| `OwnershipConflict` | Another owner controls the same resource name. Choose a distinct name before retrying. |
| `ReadFailed` or `UpstreamNotReady` | Check API access and the upstream Ready condition. A failed read or write can also leave the previous status in place. |
| `AdminConflict` | The SSOUser name, username or email conflicts with the Package administrator. Choose a separate account. |
| `InvalidClient` | Check callback URLs, permission names and the Secret name on the client. |
| `WaitingForGroups` | New logins to this client are blocked. Check the [groups granting access](sso-group.md#status-and-revocation) and correct any missing members. |
